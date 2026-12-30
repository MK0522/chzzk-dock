package app

import (
	"bytes"
	"chzzk-dock/internal/core"
	"chzzk-dock/internal/streamdeck"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeckCaptureOne(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := newTestServer(t)
	if err := core.SaveOverlayLayers([]core.OverlayLayer{{ID: "chzzk", Name: "a"}, {ID: "ad-hud", Name: "b"}}); err != nil {
		t.Fatal(err)
	}
	trigger := func() int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "http://127.0.0.1/overlay-layers/action", bytes.NewBufferString(`{"id":"chzzk","action":"layerCapture","excludeFromCapture":false}`))
		r.Header.Set("X-Requested-With", "ChzzkDock")
		r.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: core.GetDockSessionToken()})
		s.Handler().ServeHTTP(w, r)
		return w.Code
	}
	if trigger() != http.StatusConflict {
		t.Fatal("must block changes while global capture exclusion is on")
	}
	if err := core.SaveOverlayCaptureExclude(false); err != nil {
		t.Fatal(err)
	}
	if n := trigger(); n != 200 {
		t.Fatalf("expected successful change, got %d", n)
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "ChzzkObsDock", "overlay_settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var after struct{ Layers []core.OverlayLayer }
	if json.Unmarshal(b, &after) != nil || len(after.Layers) != 2 || after.Layers[0].CaptureExcluded() || !after.Layers[1].CaptureExcluded() {
		t.Fatal("capture changed wrong layer")
	}
}

func TestDeckAdExpiresAfterFailedRefresh(t *testing.T) {
	d := &deckController{}
	d.storeAd("a", 1, &AdTimelineState{IsLive: true})
	if d.adSnapshot("a", 1).isLive == nil {
		t.Fatal("missing current state")
	}
	d.ad.updated = time.Now().Add(-time.Minute)
	if d.adSnapshot("a", 1).canPostpone != nil {
		t.Fatal("stale postpone state")
	}
}

func TestDeckEditorPreservesConcurrentSettings(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := newTestServer(t)
	if err := core.SaveOverlayLayers([]core.OverlayLayer{{ID: "chzzk", Name: "A", Enabled: true, RestoreChannel: "active"}}); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveOverlayCaptureExclude(false); err != nil {
		t.Fatal(err)
	}
	update := func(query string) {
		view, err := core.ReadOverlayStatus(0)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("PUT", "http://127.0.0.1/overlay-layers?preserveRuntime=1&revision="+s.overlayRevisionToken(view.Revision)+query, bytes.NewBufferString(`[{"id":"chzzk","name":"renamed","excludeFromCapture":false}]`))
		r.Header.Set("X-Requested-With", "ChzzkDock")
		r.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: core.GetDockSessionToken()})
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("PUT status %d", w.Code)
		}
	}
	stale := httptest.NewRequest("PUT", "/overlay-layers?preserveRuntime=1&revision=old", bytes.NewBufferString("[]"))
	rejected := httptest.NewRecorder()
	s.handleOverlayLayers(rejected, stale)
	if rejected.Code != http.StatusConflict {
		t.Fatalf("stale editor got %d", rejected.Code)
	}
	update("")
	layers, err := core.LoadOverlayLayers()
	if err != nil || len(layers) != 1 || layers[0].Name != "renamed" || !layers[0].Enabled || layers[0].RestoreChannel != "active" || !layers[0].CaptureExcluded() {
		t.Fatal("stale editor overwrote runtime")
	}
	update("&captureId=chzzk")
	layers, err = core.LoadOverlayLayers()
	if err != nil || len(layers) != 1 || layers[0].CaptureExcluded() {
		t.Fatal("explicit capture edit rejected")
	}
}

func TestDeckRouteUnavailableWithoutBridge(t *testing.T) {
	r := httptest.NewRequest("POST", "http://127.0.0.1/streamdeck/v1", nil)
	w := httptest.NewRecorder()
	newTestServer(t).Handler().ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("uninitialized bridge status=%d, want 404", w.Code)
	}
}

func TestDeckExplicitCaptureTarget(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := newTestServer(t)
	const id = "deck-test-isolated-z85D"
	if err := core.SaveOverlayLayers([]core.OverlayLayer{{ID: id, Name: "not running", URL: "https://example.invalid/"}}); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveOverlayCaptureExclude(false); err != nil {
		t.Fatal(err)
	}
	cmd := streamdeck.DeckCommand{Action: "overlay.capture", ID: id}
	ctx := context.Background()
	if got := s.deckOverlay(ctx, cmd, ""); got != "invalid_action" {
		t.Fatalf("blind toggle should be refused, got %q", got)
	}
	on := true
	cmd.Enabled = &on
	for i := 0; i < 2; i++ {
		if got := s.deckOverlay(ctx, cmd, ""); got != "" {
			t.Fatalf("set exclusion: %q", got)
		}
		layers, err := core.LoadOverlayLayers()
		if err != nil || len(layers) != 1 || !layers[0].CaptureExcluded() {
			t.Fatal("stale key exposed the source")
		}
	}
	if err := core.SaveOverlayCaptureExclude(true); err != nil {
		t.Fatal(err)
	}
	on = false
	if got := s.deckOverlay(ctx, cmd, ""); got != "capture_locked" {
		t.Fatalf("override global lock: %q", got)
	}
}

func TestDeckWindowResultRequiresObservation(t *testing.T) {
	no := func() bool { return false }
	noStart := func() string { t.Fatal("should not spawn an existing window"); return "" }
	bg := func() string { return "background" }
	front := func() string { return "foreground" }
	closed := func() string { return "closed" }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, failure := confirmToolWindow(ctx, "restored", noStart, bg, no); failure != "unconfirmed" {
		t.Fatalf("restore ACK alone must not mean done: %q", failure)
	}
	if _, failure := confirmToolWindow(ctx, "closed", noStart, front, no); failure != "unconfirmed" {
		t.Fatalf("close ACK alone must not mean done: %q", failure)
	}
	if stopped, failure := confirmToolWindow(ctx, "closed", noStart, closed, no); !stopped || failure != "" {
		t.Fatalf("close observation: %v %q", stopped, failure)
	}
	if _, failure := confirmToolWindow(ctx, "restored", noStart, front, func() bool { return true }); failure != "window_blocked" {
		t.Fatalf("modal must not confirm an actionable tool: %q", failure)
	}

	started := time.Now()
	startCalls := 0
	ready := func() string {
		if time.Since(started) < 100*time.Millisecond {
			return "closed"
		}
		return "foreground"
	}
	if stopped, failure := confirmToolWindow(context.Background(), "absent", func() string {
		startCalls++
		return ""
	}, ready, no); stopped || failure != "" || startCalls != 1 {
		t.Fatalf("first open must wait for native visibility: %v %q %d", stopped, failure, startCalls)
	}
}

func TestDeckOBSReadiness(t *testing.T) {
	s := newTestServer(t, func(cfg *ServerConfig) { cfg.Port = 55715 })
	originalArgs := os.Args
	t.Cleanup(func() { os.Args = originalArgs })
	os.Args = []string{"chzzk-dock.exe", "--obs-launch"}
	if !isObsLaunchMode() {
		t.Fatal("OBS launch mode was not recognized")
	}

	for _, tc := range []struct {
		name, host, remote, header string
		want                       int
	}{
		{"OBS", "127.0.0.1:55715", "127.0.0.1:55716", "ChzzkDock", 200},
		{"missing header", "127.0.0.1:55715", "127.0.0.1:55716", "", 403},
		{"invalid host", "example.invalid:55715", "127.0.0.1:55716", "ChzzkDock", 403},
		{"nonlocal peer", "127.0.0.1:55715", "192.0.2.9:55716", "ChzzkDock", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "http://"+tc.host+"/obs-plugin/ready", nil)
			r.RemoteAddr = tc.remote
			r.Header.Set("X-Requested-With", tc.header)
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status=%d want %d", w.Code, tc.want)
			}
			if tc.want == 200 && (w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Body.String() != fmt.Sprintf("CHZZK-DOCK/1 %d %d\n", os.Getpid(), s.Port())) {
				t.Fatal("OBS plugin requires exact PID/port readiness response without caching")
			}
		})
	}
}

func TestDeckBroadcastStatus(t *testing.T) {
	s := newTestServer(t)
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{200, `{"code":200,"content":{"status":"OPEN"}}`, "true"},
		{200, `{"code":200,"content":{"status":"CLOSE"}}`, "false"},
		{200, `{"code":200,"content":{"status":"CLOSED"}}`, "false"},
		{200, `{"code":200,"content":{"status":"UNKNOWN"}}`, "null"},
		{200, `{"code":200,"content":{}}`, "null"},
		{403, `{"code":403,"content":{"status":"CLOSE"}}`, "null"},
		{200, `not-json`, "null"},
	} {
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/polling/v2/channels/test/live-status" || r.Method != "GET" || r.Header.Get("Cookie") != "" {
				t.Errorf("wrong request or cookies sent")
			}
			w.WriteHeader(tc.status)
			fmt.Fprint(w, tc.body)
		}))
		s.chzzkAPIBaseURL = svr.URL
		got, _ := json.Marshal(s.deckBroadcastStatus(context.Background(), "test"))
		svr.Close()
		if string(got) != tc.want {
			t.Fatalf("%s: got %s want %s", tc.body, got, tc.want)
		}
	}
}

func TestDeckThemeCommandChangesSettingAndEvent(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := newTestServer(t)
	original := core.LoadSettings()
	t.Cleanup(func() { _ = core.SaveSettings(original) })
	st := original
	st.SetThemeMode("dark")
	if err := core.SaveSettings(st); err != nil {
		t.Fatal(err)
	}
	ch := make(chan dockEvent, 2)
	s.dockEventsMu.Lock()
	s.dockEventSubs[ch] = false
	s.dockEventsMu.Unlock()
	defer func() { s.dockEventsMu.Lock(); delete(s.dockEventSubs, ch); s.dockEventsMu.Unlock() }()
	d := &deckController{srv: s}
	c := d.run(context.Background(), streamdeck.DeckCommand{Action: "theme.set", Theme: "light", ExpectedTheme: "dark"}).(deckSnapshot)
	if !c.OK || c.Theme != "light" || core.LoadSettings().GetThemeMode() != "light" {
		t.Fatalf("theme not reflected: %+v", c)
	}
	select {
	case ev := <-ch:
		if ev.name != "theme" || ev.data != "light" {
			t.Fatal("wrong update")
		}
	default:
		t.Fatal("theme update not broadcast")
	}
	r := d.run(context.Background(), streamdeck.DeckCommand{Action: "theme.set", Theme: "light", ExpectedTheme: "dark"}).(deckSnapshot)
	if r.OK {
		t.Fatal("stale theme was accepted")
	}
}

func TestDeckSavedProfileSwitchRefreshesAndRejectsStaleRevision(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	const a, b = "fixture-channel-alpha", "fixture-channel-beta"
	tokens := []core.SessionToken{{NidAut: "fixture-only-a", NidSes: "fixture-cookie-a"}, {NidAut: "fixture-only-b", NidSes: "fixture-cookie-b"}, {NidAut: "fixture-expired", NidSes: "fixture-cookie-c"}}
	status := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := r.Cookie("NID_AUT")
		st := struct{ Content map[string]any }{}
		switch c.Value {
		case tokens[0].NidAut:
			st.Content = map[string]any{"loggedIn": true, "nickname": "Alpha", "userIdHash": a, "profileImageUrl": "https://nng-phinf.pstatic.net/20261216/A-1_2.png"}
		case tokens[1].NidAut:
			st.Content = map[string]any{"loggedIn": true, "nickname": "Beta", "userIdHash": b, "profileImageUrl": "https://nng-phinf.pstatic.net/path.jpg?key=private-test"}
		default:
			st.Content = map[string]any{"loggedIn": false}
		}
		_ = json.NewEncoder(w).Encode(st)
	}))
	defer status.Close()
	s := newTestServer(t, func(cfg *ServerConfig) { cfg.NaverGameAPIBaseURL = status.URL })
	seedTestSessions(t, s, tokens...)
	s.SetCachedActiveChannelId(a)
	d := &deckController{srv: s}
	call := func(cmd streamdeck.DeckCommand) deckSnapshot { return d.run(context.Background(), cmd).(deckSnapshot) }
	get := func() deckSnapshot {
		return call(streamdeck.DeckCommand{Action: "state", Groups: []string{"profiles"}})
	}
	alpha := get()
	if !alpha.OK || len(alpha.Profiles) != 2 || alpha.Profiles[0].Name != "Alpha" || alpha.ProfileID != alpha.Profiles[0].ID || alpha.AccountRevision == "" {
		t.Fatalf("wrong profile listing: %+v", alpha)
	}
	raw, _ := json.Marshal(alpha)
	if !bytes.Contains(raw, []byte("https://nng-phinf.pstatic.net/20261216/A-1_2.png")) || bytes.Contains(raw, []byte("private-test")) {
		t.Error("missing safe avatar or leaked query in signed profile view")
	}
	if unrequested := call(streamdeck.DeckCommand{Action: "state"}); unrequested.Profiles != nil {
		t.Error("profile metadata exposed outside the profiles group")
	}
	for _, tok := range tokens {
		if bytes.Contains(raw, []byte(tok.NidAut)) || bytes.Contains(raw, []byte(tok.NidSes)) {
			t.Fatal("credential leaked")
		}
	}
	if alpha.Profiles[1].ID == b {
		t.Fatal("selector exposed raw channel ID")
	}
	ch := make(chan dockEvent, 4)
	s.dockEventsMu.Lock()
	s.dockEventSubs[ch] = false
	s.dockEventsMu.Unlock()
	defer func() { s.dockEventsMu.Lock(); delete(s.dockEventSubs, ch); s.dockEventsMu.Unlock() }()
	switchTo := func(from deckSnapshot, target string) deckSnapshot {
		return call(streamdeck.DeckCommand{Action: "profile.switch", ProfileID: target, ChannelID: from.ChannelID, AccountRevision: from.AccountRevision})
	}
	unknown := switchTo(alpha, "bad")
	if unknown.OK || core.LoadConfig().Sessions[0] != tokens[0] {
		t.Fatal("unverified target activated")
	}
	beta := switchTo(alpha, alpha.Profiles[1].ID)
	if !beta.OK || beta.ChannelID != b || beta.AccountRevision == alpha.AccountRevision || beta.Paused != nil || beta.IsLive != nil || core.LoadConfig().Sessions[0] != tokens[1] {
		t.Fatalf("profile transition not confirmed: %+v", beta)
	}
	for _, route := range []string{"switch-session", "remove-session", "logout"} {
		body, _ := json.Marshal(map[string]any{"index": 1, "listRevision": alpha.AccountRevision})
		req := httptest.NewRequest("POST", "http://127.0.0.1/"+route, bytes.NewReader(body))
		req.Header.Set("X-Requested-With", "ChzzkDock")
		req.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: core.GetDockSessionToken()})
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		if res.Code != http.StatusConflict || len(core.LoadConfig().Sessions) != 3 || core.LoadConfig().Sessions[0] != tokens[1] {
			t.Fatalf("stale native %s request accepted: %d", route, res.Code)
		}
	}
	select {
	case ev := <-ch:
		if ev.name != "session-changed" || ev.data != b {
			t.Fatal("bad session event")
		}
	default:
		t.Fatal("no session event")
	}
	beta = get()
	back := switchTo(beta, alpha.ProfileID)
	if !back.OK || back.ChannelID != a || back.AccountRevision == alpha.AccountRevision {
		t.Fatalf("profile switch-back: %+v", back)
	}
	if stale := switchTo(alpha, alpha.Profiles[1].ID); stale.OK || stale.Error != "channel_changed" || core.LoadConfig().Sessions[0] != tokens[0] {
		t.Fatal("old command worked after A→B→A")
	}
	for _, route := range []string{"switch-session", "remove-session"} {
		for _, index := range []any{nil, -1, "missing"} {
			fields := map[string]any{"listRevision": back.AccountRevision}
			if index != "missing" {
				fields["index"] = index
			}
			body, _ := json.Marshal(fields)
			req := httptest.NewRequest("POST", "http://127.0.0.1/"+route, bytes.NewReader(body))
			req.Header.Set("X-Requested-With", "ChzzkDock")
			req.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: core.GetDockSessionToken()})
			res := httptest.NewRecorder()
			s.Handler().ServeHTTP(res, req)
			if res.Code != http.StatusBadRequest || len(core.LoadConfig().Sessions) != 3 || core.LoadConfig().Sessions[0] != tokens[0] {
				t.Fatalf("%s accepted invalid index %v: %d", route, index, res.Code)
			}
		}
	}
	body, _ := json.Marshal(map[string]any{"index": 1, "listRevision": back.AccountRevision})
	req := httptest.NewRequest("POST", "http://127.0.0.1/remove-session", bytes.NewReader(body))
	req.Header.Set("X-Requested-With", "ChzzkDock")
	req.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: core.GetDockSessionToken()})
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if sessions := core.LoadConfig().Sessions; res.Code != http.StatusOK || len(sessions) != 2 || sessions[0] != tokens[0] || sessions[1] != tokens[2] {
		t.Fatalf("inactive session removal failed: %d", res.Code)
	}
}

func TestDeckAvatarURL(t *testing.T) {
	const prefix = "https://nng-phinf.pstatic.net/"
	for _, good := range []string{prefix + "a.jpg", prefix + "A-b/c_D.PNG", prefix + "a.webp", prefix + "a.gif", prefix + "a.JPEG"} {
		if deckAvatarURL(good) != good {
			t.Fatalf("rejected %q", good)
		}
	}
	for _, bad := range []string{"", "http://nng-phinf.pstatic.net/a.jpg", "https://nng-phinf.pstatic.net.example.com/a.jpg", "https://nng-phinf.pstatic.net@other.com/a.jpg", "https://nng-phinf.pstatic.net:443/a.png", prefix + "a.jpg?token=x", prefix + "a.png#x", prefix + "/a.png", prefix + "../a.jpg", prefix + "a/%20.jpg", prefix + "a.svg", prefix + "a.JPEG\n", prefix + "a.jpg/x", prefix + string(bytes.Repeat([]byte("a"), 1024)) + ".jpg"} {
		if deckAvatarURL(bad) != "" {
			t.Fatalf("untrusted: %q", bad)
		}
	}
}

func TestDeckMainWindowClosed(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	ctrl := &deckController{srv: newTestServer(t)}
	snap := func(cmd streamdeck.DeckCommand) deckSnapshot {
		return ctrl.run(context.Background(), cmd).(deckSnapshot)
	}
	pin := true
	s := snap(streamdeck.DeckCommand{Action: "dock.pin", Enabled: &pin})
	if s.OK || s.Error != "window_closed" {
		t.Errorf("closed pin must not act, got %q", s.Error)
	}
	s = snap(streamdeck.DeckCommand{Action: "dock.pin"})
	if s.OK || s.Error != "invalid_action" {
		t.Errorf("missing pin value must not act, got %q", s.Error)
	}
	if got := snap(streamdeck.DeckCommand{Action: "state"}); !got.OK {
		t.Fatalf("state failed: %+v", got)
	} else {
		raw, _ := json.Marshal(got)
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		if fields["dockToggle"] != true || deckAccountScoped("dock.toggle") {
			t.Fatal("dock toggle must be advertised without a channel")
		}
		if state := fields["dockWindow"]; state != "closed" {
			t.Errorf("unopened dock state must be closed, got %v", state)
		}
		if actual, ok := fields["dockTopmost"]; !ok || actual != nil {
			t.Errorf("unopened dock must report null, got %v/%t", actual, ok)
		}
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "ChzzkObsDock", "dock_window.json")); !os.IsNotExist(err) {
		t.Errorf("closed pin persisted settings: %v", err)
	}
}

func TestDeckManagementContracts(t *testing.T) {
	const cid = "fixture-channel-alpha"
	s := newTestServer(t)
	setupIsolatedConfig(t, s, cid)
	type exchange struct {
		method, path, body, reply string
		code                      int
	}
	checks := []struct {
		method, route, payload, header string
		calls                          []exchange
		status                         int
		contains                       string
	}{
		{"GET", "chat-mode", "", cid, []exchange{{"GET", "/live-setting/chat-mode", "", `{"code":"ignored by web","content":{"chatEmojiMode":false,"chatSlowModeSec":0}}`, 200}}, 200, `"slowSec":0`},
		{"GET", "chat-mode", "", cid, []exchange{{"GET", "/live-setting/chat-mode", "", `{"code":200,"content":{"chatEmojiMode":false}}`, 200}}, 502, "상태가 없습니다"},
		{"GET", "chat-mode", "", cid, []exchange{{"GET", "/live-setting/chat-mode", "", "{", 200}}, 502, "파싱 실패"},
		{"PUT", "chat-mode/emoji", `{"enabled":false}`, cid, []exchange{{"PATCH", "/live-setting/chat-mode/emoji", `{"chatEmojiMode":false}`, "", 200}, {"GET", "/live-setting/chat-mode", "", "{", 200}}, 502, "변경 결과 확인 실패"},
		{"PUT", "chat-mode/slow", `{"slowSec":0}`, cid, []exchange{{"PATCH", "/live-setting/chat-mode/slow", `{"chatSlowModeSec":0}`, "", 200}, {"GET", "/live-setting/chat-mode", "", `{"content":{"chatEmojiMode":true,"chatSlowModeSec":0}}`, 200}}, 200, `"slowSec":0`},
		{"PUT", "chat-mode/slow", `{"slowSec":0}`, "wrong-fixture-channel", nil, 409, "계정이 변경"},
		{"PUT", "remote/pause", `{"active":false}`, cid, []exchange{{"PUT", "/donations/pause-active", `{"active":false}`, `{"code":200}`, 200}}, 200, `"paused":false`},
		{"PUT", "remote/pause", `{"active":true}`, cid, []exchange{{"PUT", "/donations/pause-active", `{"active":true}`, `{"code":403}`, 200}}, 502, "정지/재개 변경 실패"},
		{"PUT", "remote/pause", `{"active":true}`, cid, []exchange{{"PUT", "/donations/pause-active", `{"active":true}`, `{"message":"fixture forbidden"}`, 403}}, 403, "fixture forbidden"},
		{"POST", "remote/command", `{"command":"SKIP"}`, cid, []exchange{{"GET", "/donations/pause-active", "", `{"code":200,"content":{"active":false}}`, 200}, {"POST", "/donations/command", `{"command":"SKIP"}`, `{"code":200}`, 200}}, 200, `"command":"SKIP"`},
		{"POST", "remote/command", `{"command":"SKIP"}`, cid, []exchange{{"GET", "/donations/pause-active", "", `{"code":200,"content":{"active":true}}`, 200}}, 409, "정지 중"},
	}
	for _, tc := range checks {
		t.Run(tc.method+" "+tc.route+"/"+tc.contains, func(t *testing.T) {
			seen := 0
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if seen >= len(tc.calls) {
					t.Error("unexpected extra upstream call")
					w.WriteHeader(500)
					return
				}
				q := tc.calls[seen]
				seen++
				b, _ := io.ReadAll(r.Body)
				wantContentType := ""
				if q.body != "" {
					wantContentType = "application/json"
				}
				if r.Method != q.method || r.URL.Path != "/manage/v1/channels/"+cid+q.path || string(b) != q.body || r.Header.Get("Content-Type") != wantContentType {
					t.Errorf("unexpected upstream request %s %s: %s", r.Method, r.URL.Path, b)
				}
				w.WriteHeader(q.code)
				_, _ = io.WriteString(w, q.reply)
			}))
			defer upstream.Close()
			before := s.chzzkAPIBaseURL
			s.chzzkAPIBaseURL = upstream.URL
			defer func() { s.chzzkAPIBaseURL = before }()
			r := httptest.NewRequest(tc.method, "http://127.0.0.1/chzzkdock/"+tc.route, strings.NewReader(tc.payload))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Requested-With", "ChzzkDock")
			r.Header.Set("X-ChzzkDock-Channel", tc.header)
			r.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: core.GetDockSessionToken()})
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) || seen != len(tc.calls) {
				t.Fatalf("status=%d want=%d body=%q calls=%d want=%d", w.Code, tc.status, w.Body.String(), seen, len(tc.calls))
			}
		})
	}
	t.Run("deck rejects HTTP-200 response with malformed envelope code", func(t *testing.T) {
		ttl := streamdeck.DeckLive{}
		for _, raw := range []string{`{"code":403,"content":{"chatEmojiMode":false,"chatSlowModeSec":0}}`, `{"code":"200","content":{"chatEmojiMode":false,"chatSlowModeSec":0}}`, `{"code":200,"content":{"chatEmojiMode":false}}`} {
			request := func(_ context.Context, method, path string, body io.Reader, _ string) (int, []byte, error) {
				if method == "PATCH" {
					b, _ := io.ReadAll(body)
					if string(b) != `{"chatEmojiMode":false}` {
						t.Fatalf("invalid PATCH: %s", b)
					}
					return 200, []byte(`{"code":200}`), nil
				}
				return 200, []byte(raw), nil
			}
			no := false
			result := ttl.Run(context.Background(), streamdeck.DeckCommand{Action: "chat.emoji", Enabled: &no, ChannelID: cid}, cid, request, func() bool { return true })
			s := ttl.Snapshot(cid)
			if result != "unconfirmed" || s.EmojiOnly != nil || s.SlowSec != nil {
				t.Fatalf("bad response accepted: %s %+v", result, s)
			}
		}
	})
}

func TestDeckAdCachePersistsAndResetsOnAccountChange(t *testing.T) {
	var d deckController
	remained := 2
	d.storeAd("ch1", 1, &AdTimelineState{IsLive: true, RemainedPostponeCount: &remained})

	snap := d.adSnapshot("ch1", 1)
	if snap.isLive == nil || !*snap.isLive || snap.canPostpone == nil || !*snap.canPostpone || snap.remained == nil || *snap.remained != 2 {
		t.Fatalf("expected cached ad state to persist across non-group polls, got %+v", snap)
	}
	if other := d.adSnapshot("ch2", 1); other.canPostpone != nil || other.isLive != nil || other.remained != nil {
		t.Fatalf("expected cache reset on channel change, got %+v", other)
	}
	d.storeAd("ch1", 1, &AdTimelineState{IsLive: true, RemainedPostponeCount: &remained})
	if otherRev := d.adSnapshot("ch1", 2); otherRev.canPostpone != nil {
		t.Fatalf("expected cache reset on revision change, got %+v", otherRev)
	}
}
