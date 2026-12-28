package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"chzzk-dock/core"
)

func TestRemoteParityHandlers(t *testing.T) {
	const cid = "mock-channel"
	setupIsolatedConfig(t, cid)
	var paused, miss, failed atomic.Bool
	var puts, commands, saves atomic.Int32
	var before, after atomic.Value
	before.Store(`{"missionDonationId":"abc","status":"pending","missionEndTime":"2098-01-01T00:00:00Z"}`)
	after.Store(`{"code":200,"content":{"missionEndTime":"2098-01-01T00:00:00Z"}}`)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		raw, _ := io.ReadAll(r.Body)
		send := func(s string) { _, _ = io.WriteString(w, `{"code":200,"content":`+s+"}") }
		if failed.Load() {
			_, _ = io.WriteString(w, `{"code":500}`)
			return
		}
		switch strings.TrimPrefix(r.URL.Path, "/manage/v1/channels/"+cid+"/") {
		case "donations/missions/abc":
			if r.Method != "GET" {
				t.Error("preflight method")
			}
			send(before.Load().(string))
		case "donations/mission/approve", "donations/mission/reject":
			if string(raw) != `{"missionDonationId":"abc"}` || r.Method != "PUT" {
				t.Errorf("approve/reject %s %s", r.Method, raw)
			}
			puts.Add(1)
			_, _ = io.WriteString(w, after.Load().(string))
		case "donations/mission/succeed", "donations/mission/fail":
			if len(raw) != 0 || r.URL.Query().Get("missionDonationId") != "abc" || r.Method != "PUT" {
				t.Error("settlement method")
			}
			puts.Add(1)
			_, _ = io.WriteString(w, after.Load().(string))
		case "donations/pause-active":
			if paused.Load() {
				send(`{"active":true}`)
			} else {
				send(`{"active":false}`)
			}
		case "donations/chat-alert-setting":
			if r.Method == "PATCH" {
				if string(raw) != `{"ttsVolume":28}` {
					t.Errorf("whole setting overwritten %s", raw)
				}
				saves.Add(1)
				send("null")
				return
			}
			if miss.Load() {
				send(`{"ttsVolume":10,"alertVolume":39,"alertActive":true}`)
			} else {
				send(`{"ttsVolume":10,"ttsActive":true,"alertVolume":39,"alertActive":true}`)
			}
		case "donations/video-alert-setting":
			send(`{"videoVolume":40,"alertVolume":50,"alertActive":true}`)
		case "donations/video-setting":
			send(`{"donationActive":false}`)
		case "donations/mission-alert-setting":
			send(`{"alertVolume":23,"alertActive":true}`)
		case "tts/replay-command":
			if string(raw) != `{"command":"SUBSCRIPTION_TTS_REPLAY","newsFeedNo":88}` {
				t.Errorf("replay body %s", raw)
			}
			commands.Add(1)
			send("null")
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer mock.Close()
	oldBase, oldClient := chzzkApiBaseURL, httpClient
	t.Cleanup(func() { chzzkApiBaseURL = oldBase; httpClient = oldClient })
	chzzkApiBaseURL, httpClient = mock.URL, mock.Client()
	run := func(handler http.HandlerFunc, method, channel, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/chzzkdock/remote/test", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-ChzzkDock-Channel", channel)
		w := httptest.NewRecorder()
		handler(w, req)
		if w.Code != want {
			t.Fatalf("want %d got %d: %s", want, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	do := func(cmd string, want int) string {
		t.Helper()
		return run(handleChzzkRemoteMissionPut(cmd), "PUT", cid, `{"missionDonationId":"abc"}`, want)
	}
	run(handleChzzkRemoteMissionPut("approve"), "PUT", "other", `{"missionDonationId":"abc"}`, 409)
	do("succeed", 409)
	do("approve", 200)
	after.Store(`{"code":200,"content":true}`)
	do("reject", 200)
	before.Store(`{"missionDonationId":"abc","status":"other"}`)
	do("fail", 409)
	before.Store(`{"missionDonationId":"wrong","status":"EXPIRED"}`)
	do("fail", 409)
	before.Store(`{"missionDonationId":"abc","status":"EXPIRED"}`)
	do("succeed", 409)
	after.Store(`{"code":200,"content":{"status":"COMPLETED","success":false}}`)
	do("fail", 200)
	before.Store(`{"missionDonationId":"abc","status":"APPROVED","missionEndTime":"2098-01-01 09:00:00"}`)
	if !strings.Contains(do("succeed", 200), `"success":false`) {
		t.Error("must show actual result")
	}
	after.Store(`{"code":200,"content":{"status":"COMPLETED"}}`)
	do("succeed", 502)
	before.Store(`{"missionDonationId":"abc","status":"APPROVED","missionEndTime":"2001-01-01T00:00:00Z"}`)
	do("succeed", 409)
	if puts.Load() != 5 {
		t.Fatalf("wrong mutation count %d", puts.Load())
	}
	func() { remoteMissionMu.Lock(); defer remoteMissionMu.Unlock(); do("fail", 409) }()
	run(handleChzzkRemoteStateGet, "GET", cid, "", 200)
	run(handleChzzkRemoteVolumePatch, "PATCH", cid, `{"target":"TTS","volume":28}`, 200)
	miss.Store(true)
	run(handleChzzkRemoteStateGet, "GET", cid, "", 206)
	run(handleChzzkRemoteVolumePatch, "PATCH", cid, `{"target":"TTS","volume":28}`, 409)
	run(handleChzzkRemoteVolumePatch, "PATCH", cid, `{"target":"VIDEO","volume":28}`, 409)
	if saves.Load() != 1 {
		t.Error("wrong volume writes")
	}
	run(handleChzzkRemoteCommandPost, "POST", cid, `{"command":"SUBSCRIPTION_TTS_REPLAY","newsFeedNo":88}`, 200)
	paused.Store(true)
	run(handleChzzkRemoteCommandPost, "POST", cid, `{"command":"SKIP"}`, 409)
	run(handleChzzkRemoteCommandPost, "POST", cid, `{"command":"SUBSCRIPTION_TTS_REPLAY","newsFeedNo":88}`, 409)
	run(handleChzzkRemoteCommandPost, "POST", cid, `{"command":"PLAY"}`, 400)
	if commands.Load() != 1 {
		t.Error("wrong command count")
	}
	run(handleChzzkRemoteAdPostponePost, "POST", "other", "{}", 409)
	failed.Store(true)
	run(handleChzzkRemoteStateGet, "GET", cid, "", 502)
	run(handleChzzkRemoteFeedsGet, "GET", cid, "", 502)
	do("fail", 502)
}

func TestRemoteActionEnvelopeTolerance(t *testing.T) {
	const cid = "mock-channel"
	setupIsolatedConfig(t, cid)
	var replyStatus atomic.Int32
	var replyBody atomic.Value
	replyStatus.Store(http.StatusOK)
	replyBody.Store(`{}`)

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/manage/v1/channels/"+cid+"/") {
		case "donations/pause-active":
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"code":200,"content":{"active":false}}`)
		case "tts/replay-command":
			w.WriteHeader(int(replyStatus.Load()))
			if b := replyBody.Load().(string); b != "" {
				_, _ = io.WriteString(w, b)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mock.Close()
	oldBase, oldClient := chzzkApiBaseURL, httpClient
	t.Cleanup(func() { chzzkApiBaseURL = oldBase; httpClient = oldClient })
	chzzkApiBaseURL, httpClient = mock.URL, mock.Client()

	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   int
	}{
		{"200 empty json", http.StatusOK, `{}`, http.StatusOK},
		{"200 empty body", http.StatusOK, ``, http.StatusOK},
		{"204 no content", http.StatusNoContent, ``, http.StatusOK},
		{"200 explicit code 200", http.StatusOK, `{"code":200,"content":null}`, http.StatusOK},
		{"200 explicit code 403", http.StatusOK, `{"code":403}`, http.StatusBadGateway},
		{"200 malformed code", http.StatusOK, `{"code":"200"}`, http.StatusBadGateway},
		{"200 non-json", http.StatusOK, `<html>login</html>`, http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replyStatus.Store(int32(tc.status))
			replyBody.Store(tc.body)
			req := httptest.NewRequest("POST", "/chzzkdock/remote/command", strings.NewReader(`{"command":"DONATION_TTS_REPLAY","newsFeedNo":12}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-ChzzkDock-Channel", cid)
			w := httptest.NewRecorder()
			handleChzzkRemoteCommandPost(w, req)
			if w.Code != tc.want {
				t.Fatalf("%s: got %d want %d body=%s", tc.name, w.Code, tc.want, w.Body.String())
			}
		})
	}
}

func awaitRemoteHistory(t *testing.T, job *remoteHistoryJob) remoteHistoryResult {
	t.Helper()
	select {
	case <-job.done:
		return job.result
	case <-time.After(3 * time.Second):
		t.Fatal("history job did not finish")
		return remoteHistoryResult{}
	}
}

func TestRemoteHistorySharedChangeOnly(t *testing.T) {
	events := make(chan dockEvent, 15)
	h := newRemoteHistoryBroker(func(event dockEvent) { events <- event })
	a := remoteHistoryAccount{"fixture", 11}
	sc := remoteHistoryScope{a, "DONATION,VIDEO", 20}
	var active atomic.Bool
	active.Store(true)
	var reads, version atomic.Int32
	const envelope = "{\"code\":200,\"content\":{\"data\":[{\"newsFeedNo\":1,\"newsFeedType\":\"DONATION_CHAT_CURRENCY\",\"message\":\"sample\"}]}}"
	first := make(chan struct{})
	release := make(chan struct{})
	paths := make(chan string, 8)
	request := func(_ context.Context, method, path string, body io.Reader, contentType string) (int, []byte, error) {
		paths <- path
		if method != http.MethodGet || body != nil || contentType != "" {
			t.Fatalf("unexpected request method: %s", method)
		}
		if reads.Add(1) == 1 {
			close(first)
			<-release
		}
		if version.Load() > 0 {
			return http.StatusOK, []byte(strings.ReplaceAll(envelope, "sample", "updated")), nil
		}
		return http.StatusOK, []byte(envelope), nil
	}
	x := h.watch("remote-view-one", sc, request, active.Load)
	<-first
	y := h.watch("remote-view-two", sc, request, active.Load)
	if x != y {
		t.Fatal("same-scope concurrent requests did not share an upstream read")
	}
	close(release)
	one := awaitRemoteHistory(t, x)
	if firstPath := <-paths; !strings.Contains(firstPath, "size=20&typeFilters=DONATION%2CVIDEO") {
		t.Fatal(firstPath)
	}
	if reads.Load() != 1 || one.status != 200 || len(events) != 1 {
		t.Fatalf("reads %d events %d status %d", reads.Load(), len(events), one.status)
	}
	ev := <-events
	var update remoteFeedWire
	if json.Unmarshal([]byte(ev.data), &update) != nil || update.History == nil || update.History.Revision != one.revision || string(update.History.Feeds) != string(one.feeds) {
		t.Fatalf("bad snapshot: %s", ev.data)
	}

	unchanged := awaitRemoteHistory(t, h.watch("remote-view-one", sc, request, active.Load))
	if reads.Load() != 2 || unchanged.revision != one.revision || len(events) != 0 {
		t.Fatal("unchanged fresh read sent another update")
	}
	version.Add(1)
	for i := 0; i < 12; i++ {
		h.schedule(a)
	}
	select {
	case event := <-events:
		if !strings.Contains(event.data, "updated") {
			t.Fatal(event.data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("scheduled read did not publish")
	}
	if reads.Load() != 3 {
		t.Fatalf("burst read count = %d", reads.Load())
	}
	diff := remoteHistoryScope{a, "VIDEO", 10}
	other := awaitRemoteHistory(t, h.watch("remote-view-three", diff, request, active.Load))
	if other.revision == one.revision || reads.Load() != 4 {
		t.Fatal("different scope was merged")
	}
	active.Store(false)
	if ev.current == nil || ev.current() {
		t.Fatal("previous account event remained deliverable")
	}
}

func TestRemoteHistoryCommandInvalidation(t *testing.T) {
	events := make(chan dockEvent, 4)
	h := newRemoteHistoryBroker(func(event dockEvent) { events <- event })
	a := remoteHistoryAccount{"fixture", 21}
	sc := remoteHistoryScope{a, "VIDEO", 20}
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	request := func(_ context.Context, method, path string, body io.Reader, contentType string) (int, []byte, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return 200, []byte("{\"code\":200,\"content\":[{\"id\":\"before\"}]}"), nil
		}
		return 200, []byte("{\"code\":200,\"content\":[{\"id\":\"after\"}]}"), nil
	}
	job := h.watch("remote-view-one", sc, request, func() bool { return true })
	<-started
	h.invalidate(a)
	close(release)
	result := awaitRemoteHistory(t, job)
	if result.status != http.StatusConflict || result.feeds != nil {
		t.Fatalf("pre-command read was accepted: %+v", result)
	}
	select {
	case event := <-events:
		if strings.Contains(event.data, "before") || !strings.Contains(event.data, "after") {
			t.Fatal(event.data)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fresh read was not published")
	}
	if calls.Load() != 2 {
		t.Fatalf("calls %d", calls.Load())
	}
}

func TestRemoteHistoryRecoversAfterTransientInactive(t *testing.T) {
	h := newRemoteHistoryBroker(func(dockEvent) {})
	a := remoteHistoryAccount{"fixture", 22}
	sc := remoteHistoryScope{a, "VIDEO", 20}
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var active atomic.Bool
	active.Store(true)
	request := func(_ context.Context, method, path string, body io.Reader, contentType string) (int, []byte, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return 200, []byte(`{"code":200,"content":[{"id":"stale"}]}`), nil
		}
		return 200, []byte(`{"code":200,"content":[{"id":"fresh"}]}`), nil
	}
	job := h.watch("remote-view-one", sc, request, active.Load)
	<-started
	active.Store(false)
	close(release)
	first := awaitRemoteHistory(t, job)
	if first.status != http.StatusConflict {
		t.Fatalf("expected conflict while inactive, got %+v", first)
	}
	active.Store(true)
	second := awaitRemoteHistory(t, h.watch("remote-view-one", sc, request, active.Load))
	if second.status != http.StatusOK || !strings.Contains(string(second.feeds), "fresh") {
		t.Fatalf("expected recovery after active=true, got %+v", second)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 fetches, got %d", calls.Load())
	}
}

func TestRemoteAdPostponePolicy(t *testing.T) {
	one, zero := 1, 0
	for _, tc := range []struct {
		status *AdTimelineState
		can    bool
	}{
		{nil, false},
		{&AdTimelineState{IsLive: false, RemainedPostponeCount: &one}, false},
		{&AdTimelineState{IsLive: true, PostponeBlockedReason: "UNDER_1MIN", RemainedPostponeCount: &one}, false},
		{&AdTimelineState{IsLive: true, RemainedPostponeCount: &zero}, false},
		{&AdTimelineState{IsLive: true}, false},
		{&AdTimelineState{IsLive: true, RemainedPostponeCount: &one}, true},
	} {
		if tc.status.CanPostpone() != tc.can {
			t.Fatalf("wrong eligibility: %+v", tc.status)
		}
		if projection := core.AdTimelineDisplay(tc.status); tc.status == nil && projection != nil ||
			tc.status != nil && (projection == nil || projection.CanPostpone != tc.can) {
			t.Fatalf("display does not share server policy: %+v", projection)
		}
	}
}
