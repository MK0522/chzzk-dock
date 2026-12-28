package app

import (
	"chzzk-dock/internal/core"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDockUIStateAndTransientConfirmation(t *testing.T) {
	s := newTestServer(t)
	request := func(method, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.handleDockUI(w, httptest.NewRequest(method, "/dock-ui", strings.NewReader(body)))
		return w
	}
	for _, body := range []string{`{"state":{}}`, `{"source":"one"}`, `{"source":"one","state":"` + strings.Repeat("x", 256*1024) + `"}`} {
		if w := request("POST", body); w.Code < 400 {
			t.Fatalf("invalid message accepted: %d", w.Code)
		}
	}
	if w := request("POST", `{"source":"one","state":{"settingsTab":"shortcuts"}}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := request("POST", `{"source":"two","owner":"one","confirm":0}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := request("POST", `{"source":"two","scroll":{"channel":"channel","id":"settings-panel","ratio":0.5}}`); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := request("POST", `{"source":"two","scroll":{"id":"settings-panel","ratio":1.5}}`); w.Code != 400 {
		t.Fatalf("invalid scroll ratio accepted: %d", w.Code)
	}
	var snapshot struct {
		Sequence int            `json:"sequence"`
		Source   string         `json:"source"`
		State    map[string]any `json:"state"`
		Confirm  *int           `json:"confirm"`
	}
	if err := json.Unmarshal(request("GET", "").Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Sequence != 1 || snapshot.Source != "one" || snapshot.State["settingsTab"] != "shortcuts" || snapshot.Confirm != nil {
		t.Fatalf("confirmation must not replace the restorable snapshot: %+v", snapshot)
	}
}

func TestRemoteDiagnosticRoutes(t *testing.T) {
	const channel = "private_channel_1234567890"
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manage/v1/channels/" + channel + "/streaming-info":
			w.WriteHeader(503)
		case "/manage/v1/channels/" + channel + "/donations/pause-active":
			io.WriteString(w, `{"code":200,"content":{"active":false}}`)
			return
		case "/manage/v1/channels/" + channel + "/donations/command":
			w.WriteHeader(409)
		default:
			t.Errorf("unexpected mock path %s", r.URL.Path)
			w.WriteHeader(404)
		}
		io.WriteString(w, "{\"code\":409,\"message\":\"private-server-message\"}")
	}))
	defer mock.Close()
	s := newTestServer(t, func(cfg *ServerConfig) {
		cfg.ChzzkAPIBaseURL = mock.URL
		cfg.HTTPClient = mock.Client()
	})
	setupIsolatedConfig(t, s, channel)
	if err := core.InitSessionLog(); err != nil {
		t.Fatal(err)
	}
	defer core.FinalizeSessionLog()
	router := s.Handler()
	post := func(path, body string, auth bool, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/chzzkdock/remote/"+path+"?test=private-query", strings.NewReader(body))
		req.Host = "localhost:8081"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-ChzzkDock-Channel", channel)
		if auth {
			req.Header.Set("X-Requested-With", "ChzzkDock")
			req.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: core.GetDockSessionToken()})
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("%s got %d, expected %d", path, w.Code, want)
		}
	}
	logPath := filepath.Join(core.GetLogDir(), "remote", "remote.log")
	post("diagnostic", "\"STATE_FAILED\"", false, 403)
	post("diagnostic", "\"private-diagnostic\"", true, 400)
	post("command", "{}", false, 403)
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatal("unauthorized or arbitrary messages must not create logs")
	}
	post("diagnostic", "\"STATE_FAILED\"", true, 204)
	post("command", "{\"command\":\"PLAY\",\"donationId\":\"private-donation\"}", true, 409)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); s.watchRemoteAccount(ctx, channel) }()
	for ctx.Err() == nil {
		data, _ := os.ReadFile(logPath)
		if strings.Contains(string(data), "feed INFO_FAILED") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	buf, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	trace := string(buf)
	if strings.Contains(trace, "private") || strings.Contains(trace, "://") {
		t.Fatal("log contains a private identifier, user input, server error, or URL")
	}
	for _, want := range []string{"ui STATE_FAILED", "command RECEIVED", "command.PLAY HTTP_ERROR http=409", "feed INFO_FAILED http=503 retry_ms=3000"} {
		if strings.Count(trace, want) != 1 {
			t.Error("expected one occurrence", want)
		}
	}
}

func TestLoadAppVersion(t *testing.T) {
	s := newTestServer(t)
	if s.appVersionLoadErr != nil || strings.TrimSpace(s.AppVersion()) == "" || s.AppVersion() == "v0.0.0-dev" {
		t.Fatalf("invalid versioninfo.json: %q, %v", s.AppVersion(), s.appVersionLoadErr)
	}
}

func TestSendStaticAssetDisablesCaching(t *testing.T) {
	w := httptest.NewRecorder()
	sendStaticAsset(w, "app.js", []byte("console.log(1);"))
	if w.Header().Get("Cache-Control") == "" {
		t.Fatal("expected Cache-Control header on static asset")
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("unexpected Content-Type: %s", w.Header().Get("Content-Type"))
	}
}

func TestPartyDonationWriteDeadlineOverride(t *testing.T) {
	channelID := "chan_1234567890abcdef"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(250 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"content":{"participating":true,"info":{"partyNo":7,"status":"PLAYING","isHost":true,"host":{"channelId":"` + channelID + `","partyMemberNo":1},"guests":[]}}}`))
	}))
	defer upstream.Close()

	s := newTestServer(t, func(cfg *ServerConfig) {
		cfg.ChzzkAPIBaseURL = upstream.URL
		cfg.HTTPClient = upstream.Client()
	})
	setupIsolatedConfig(t, s, channelID)

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope, cancel, ok := s.openPartyDonationScope(w, r, channelID, 7)
		if !ok {
			return
		}
		defer cancel()
		_, _ = scope.Status()
		respondOK(w, map[string]any{"ok": true})
	}))
	srv.Config.WriteTimeout = 150 * time.Millisecond
	srv.Start()
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		t.Fatalf("expected write deadline override to keep response alive, got error: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("unexpected response: status=%d body=%s", resp.StatusCode, string(body))
	}
}

func TestWatchPartiesUpstreamError(t *testing.T) {
	channelID := "chan_1234567890abcdef"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"code":502,"message":"upstream error"}`))
	}))
	defer upstream.Close()

	s := newTestServer(t, func(cfg *ServerConfig) {
		cfg.ChzzkAPIBaseURL = upstream.URL
		cfg.HTTPClient = upstream.Client()
	})
	setupIsolatedConfig(t, s, channelID)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/chzzkdock/watch-parties", nil)
	s.handleChzzkWatchPartiesGet(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on upstream failure, got %d (%s)", w.Code, w.Body.String())
	}
}

func TestDiagnosticLogEmbeddedAssets(t *testing.T) {
	s := newTestServer(t)
	for _, c := range []struct{ path, contentType, marker string }{
		{"/ui/diagnostic-log/index.html", "text/html", "로그 폴더 열기"},
		{"/ui/diagnostic-log/app.js", "javascript", "diagnostic-log:"},
		{"/ui/diagnostic-log/style.css", "text/css", ".window-bar"},
	} {
		t.Run(c.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			s.handleStaticUI(w, httptest.NewRequest(http.MethodGet, c.path, nil))
			if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), c.contentType) || !strings.Contains(w.Body.String(), c.marker) {
				t.Fatalf("embedded view returned %d, content-type %q, want %q marker %q", w.Code, w.Header().Get("Content-Type"), c.contentType, c.marker)
			}
		})
	}
}
