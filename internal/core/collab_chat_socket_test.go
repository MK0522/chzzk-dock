package core

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gorilla/websocket"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const viewerTestChannel = "0123456789abcdef0123456789abcdef"

func TestViewerChatGuestSocket(t *testing.T) {
	for _, status := range []string{"OPEN", "CLOSE"} {
		t.Run(status, func(t *testing.T) { testViewerChatGuestSocket(t, status) })
	}
}

func testViewerChatGuestSocket(t *testing.T, status string) {
	ready := make(chan struct{}, 1)
	up := websocket.Upgrader{}
	mux := http.NewServeMux()
	mux.HandleFunc("/channels/"+viewerTestChannel+"/live-status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected credentials")
		}
		w.Write([]byte(`{"code":200,"content":{"status":"` + status + `","chatActive":true,"chatChannelId":"room_1","adult":false}}`))
	})
	mux.HandleFunc("/access-token", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("channelId") != "room_1" || r.URL.Query().Get("chatType") != "STREAMING" || r.Header.Get("Cookie") != "" {
			t.Error("wrong token request")
		}
		w.Write([]byte(`{"code":200,"content":{"accessToken":"fixture"}}`))
	})
	mux.HandleFunc("/chat", func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		ws.SetReadDeadline(time.Now().Add(3 * time.Second))
		var got struct {
			Cmd  int
			CID  string
			SID  string
			Body map[string]any `json:"bdy"`
		}
		if err := ws.ReadJSON(&got); err != nil || got.Cmd != 100 || got.CID != "room_1" || got.Body["uid"] != nil || got.Body["auth"] != "READ" || got.Body["accTkn"] != "fixture" {
			t.Errorf("unexpected connection: %+v %v", got, err)
			return
		}
		ws.WriteJSON(map[string]any{"cmd": 10100, "bdy": map[string]string{"sid": "test-session"}})
		got.Body = nil
		if err := ws.ReadJSON(&got); err != nil || got.Cmd != 5101 || got.SID != "test-session" || got.Body["recentMessageCount"] != float64(50) {
			t.Errorf("unexpected history request: %+v %v", got, err)
			return
		}
		select {
		case <-ready:
		case <-time.After(time.Second):
			t.Error("connection readiness waited for chat history")
		}
		ws.WriteJSON(json.RawMessage(`{"cmd":0}`))
		if err := ws.ReadJSON(&got); err != nil || got.Cmd != 10000 {
			t.Errorf("wrong pong: %v", err)
			return
		}
		ws.WriteJSON(json.RawMessage(`{"cmd":93101,"cid":"room_1","bdy":[{"msg":"live","msgTime":1763456789001,"msgTypeCode":1,"msgStatusType":"NORMAL","profile":{"nickname":"viewer","streamingProperty":{"nicknameColor":{"colorCode":"FF8040"}}}},{"msg":"private","msgTypeCode":1,"msgStatusType":"HIDDEN","profile":{"nickname":"hidden"}}]}`))
		ws.WriteJSON(json.RawMessage(`{"cmd":15101,"cid":"room_1","bdy":{"messageList":[{"content":"old","messageTime":1763456788000,"messageTypeCode":1,"messageStatusType":"NORMAL","profile":"{\"nickname\":\"other\"}"}]}}`))
		if err := ws.WriteJSON(json.RawMessage(`{"cmd":94008}`)); err != nil {
			t.Error(err)
			return
		}
		// Wait for the reader to process the final frame before closing the fixture.
		_, _, _ = ws.ReadMessage()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	v := publicViewerChat{http: srv.Client(), statusBase: srv.URL + "/channels/", liveBase: srv.URL + "/channels/", tokenURL: srv.URL + "/access-token",
		dial: func(ctx context.Context, room string) (*websocket.Conn, error) {
			ws, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/chat", nil)
			return ws, err
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var rows []publicCollabRow
	var events []string
	var last time.Duration
	trace := &viewerChatTiming{started: time.Now(), id: 7, record: func(scope string, id uint64, stage, phase, result string, elapsed, stageElapsed time.Duration) {
		if scope != "viewer" || id != 7 || elapsed < last || stageElapsed < 0 || stageElapsed > elapsed {
			t.Fatal("invalid diagnostic point")
		}
		last = elapsed
		events = append(events, stage+"/"+phase+"/"+result)
	}}
	err := v.streamWithTiming(ctx, viewerTestChannel, func(batch []publicCollabRow) {
		if batch == nil {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
		rows = append(rows, batch...)
	}, trace)
	wantEvents := []string{
		"metadata_status/start/-", "metadata_status/end/ok", "token/start/-", "token/end/ok",
		"ws_upgrade/start/-", "ws_upgrade/end/ok", "session_send/start/-", "session_send/end/ok",
		"session_ack/start/-", "session_ack/end/ok", "history_send/start/-", "history_send/end/ok",
		"history_wait/start/-", "first_rows/point/live", "history_wait/end/ok",
		"history_decode/start/-", "history_decode/end/ok", "startup/end/ok",
	}
	if strings.Join(events, " ") != strings.Join(wantEvents, " ") {
		t.Fatalf("diagnostic point order: %v", events)
	}
	if !errors.Is(err, errViewerChatUnavailable) {
		t.Fatalf("moderation must end experiment: %v", err)
	}
	if len(rows) != 2 || rows[0].Text != "live" || rows[0].History || rows[0].Color != "rgb(255,128,64)" || rows[0].SentAt != 1763456789001 ||
		rows[1].Text != "old" || !rows[1].History || rows[1].Nick != "other" || rows[1].Channel != viewerTestChannel {
		t.Fatalf("unexpected rows: %+v", rows)
	}
}

func TestViewerChatTimingMetadataFallback(t *testing.T) {
	t.Setenv("CHZZK_DOCK_COLLAB_TIMING", "")
	if newViewerChatTiming() != nil {
		t.Fatal("startup trace must be off by default")
	}
	const fixture = "diagnostic-must-not-log-raw-network-data"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/live-status"):
			w.Write([]byte(`{"code":200,"content":{"status":"OPEN","chatChannelId":"room","adult":null}}`))
		case strings.HasSuffix(r.URL.Path, "/live-detail"):
			http.Error(w, fixture, http.StatusServiceUnavailable)
		default:
			t.Error("failed metadata must not reach token request")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	v := publicViewerChat{http: srv.Client(), statusBase: srv.URL + "/", liveBase: srv.URL + "/", tokenURL: srv.URL + "/token"}
	var points []string
	trace := &viewerChatTiming{started: time.Now(), record: func(_ string, _ uint64, stage, phase, result string, _, _ time.Duration) {
		points = append(points, stage+"/"+phase+"/"+result)
	}}
	err := v.streamWithTiming(context.Background(), viewerTestChannel, func([]publicCollabRow) { t.Error("no messages expected") }, trace)
	if !errors.Is(err, errViewerChatTransient) {
		t.Fatalf("unexpected fallback error: %v", err)
	}
	got := strings.Join(points, " ")
	want := "metadata_status/start/- metadata_status/end/incomplete metadata_detail/start/- metadata_detail/end/transient startup/end/transient"
	if got != want {
		t.Fatalf("diagnostic point sequence: %q", got)
	}
}

func TestViewerChatStopsBeforeRequestingToken(t *testing.T) {
	for metadata, want := range map[string]error{
		`{"status":"OPEN","chatChannelId":"room","adult":true}`: errViewerChatUnavailable,
		`{"status":"OPEN","chatChannelId":"room"}`:              errViewerChatProtocol,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/token") {
				t.Error("restricted channel reached token request")
				w.WriteHeader(403)
				return
			}
			w.Write([]byte(`{"code":200,"content":` + metadata + `}`))
		}))
		v := publicViewerChat{http: srv.Client(), statusBase: srv.URL + "/channels/", liveBase: srv.URL + "/", tokenURL: srv.URL + "/token", dial: func(context.Context, string) (*websocket.Conn, error) {
			t.Error("restricted channel reached socket")
			return nil, errViewerChatUnavailable
		}}
		err := v.stream(context.Background(), viewerTestChannel, func([]publicCollabRow) { t.Error("restricted channel emitted messages") })
		srv.Close()
		if !errors.Is(err, want) {
			t.Fatalf("expected %v, got %v", want, err)
		}
	}
}

func TestCollabNativeRowsShadeIndependentOfPaint(t *testing.T) {
	var b publicCollabBuffer
	now := time.Now()
	own, guest := viewerTestChannel, "abcdef0123456789abcdef0123456789"
	config := []byte(`{"enabled":true,"channels":[{"id":"` + own + `","mine":true},{"id":"` + guest + `"}]}`)
	if wire, _ := b.configure(now, "page", config); wire == nil {
		t.Fatal("invalid fixture roster")
	}
	delta := b.acceptViewer(now, []publicCollabRow{{Channel: guest, Nick: "fixture", Text: "ready first", SentAt: now.Add(-time.Second).UnixMilli(), History: true}})
	if len(delta.Rows) != 1 || b.all.Len() != 1 || b.byID[1].Channel != guest {
		t.Fatal("first ready room waited for the other room")
	}
	b.acceptViewer(now, []publicCollabRow{{Channel: own, Nick: "fixture", Text: "received later", SentAt: now.Add(-2 * time.Second).UnixMilli(), History: true}})
	if b.all.Len() != 2 || b.all.Front().Value.(*publicCollabEntry).Channel != own {
		t.Fatal("native order did not preserve real-send order")
	}
	batch := func(events ...publicCollabEvent) string {
		v, _ := json.Marshal(publicCollabBatch{Page: b.pageToken, Events: events})
		return string(v)
	}
	stale := batch(publicCollabEvent{publicCollabRow: publicCollabRow{ID: 1, Channel: guest}, Painted: true})
	pretend := batch(
		publicCollabEvent{publicCollabRow: publicCollabRow{ID: 20, Channel: own, Nick: "script", Text: "not a backend message"}},
		publicCollabEvent{publicCollabRow: publicCollabRow{ID: 1, Channel: guest}, Painted: true, Remove: true},
		publicCollabEvent{publicCollabRow: publicCollabRow{ID: 1, Channel: own}, Painted: true},
	)
	if painted, _ := b.acceptPaint(now, "page", pretend); painted || b.all.Len() != 2 || !b.byID[1].shownAt.IsZero() {
		t.Fatal("the renderer submitted a row, a removal, or a wrong-room receipt")
	}
	if painted, _ := b.acceptPaint(now, "page", stale); !painted || b.byID[1].shownAt.IsZero() {
		t.Fatal("valid renderer receipt not accepted")
	}
	b.configure(now, "page", []byte(strings.Replace(string(config), "{", `{"accountGeneration":2,`, 1)))
	b.acceptViewer(now, []publicCollabRow{{Channel: guest, Nick: "fixture", Text: "new account", SentAt: now.UnixMilli()}})
	if painted, _ := b.acceptPaint(now, "page", stale); painted || !b.byID[1].shownAt.IsZero() {
		t.Fatal("old document receipt crossed the account boundary")
	}
}

func TestViewerChatHistoryWaitIsIndependent(t *testing.T) {
	lateNotice := make(chan struct{}, 1)
	v := newViewerDeadlineFixture(t, func(ws *websocket.Conn) {
		send := func(frame string) bool {
			if err := ws.WriteJSON(json.RawMessage(frame)); err != nil {
				t.Error(err)
				return false
			}
			return true
		}
		if !viewerDeadlineACK(t, ws) || !send(`{"cmd":93101,"cid":"room_1","bdy":[{"msg":"first","msgTime":1763456789001,"msgTypeCode":1,"msgStatusType":"NORMAL","uid":"0123456789abcdef0123456789abcdef","profile":{"nickname":"viewer"}}]}`) {
			return
		}
		// The notice must arrive even if not one socket frame wakes the reader.
		select {
		case <-lateNotice:
		case <-time.After(time.Second):
			t.Error("history wait status depended on more socket traffic")
			return
		}
		// No history yet. Keep the real WS open past both the history target
		// and its original idle deadline using the normal app-level heartbeat.
		for range 3 {
			time.Sleep(160 * time.Millisecond)
			if !send(`{"cmd":0}`) {
				return
			}
			var pong struct{ Cmd int }
			if err := ws.ReadJSON(&pong); err != nil || pong.Cmd != 10000 {
				t.Errorf("heartbeat lost or history requested twice: %+v, %v", pong, err)
				return
			}
		}
		if !send(`{"cmd":15101,"cid":"room_1","bdy":{"messageList":[{"content":"first","messageTime":1763456789001,"messageTypeCode":1,"messageStatusType":"NORMAL","userId":"0123456789abcdef0123456789abcdef","profile":{"nickname":"viewer"}},{"content":"late history","messageTime":1763456788000,"messageTypeCode":1,"messageStatusType":"NORMAL","profile":{"nickname":"other"}}]}}`) ||
			!send(`{"cmd":93101,"cid":"room_1","bdy":[{"msg":"still live","msgTypeCode":1,"msgStatusType":"NORMAL","profile":{"nickname":"viewer"}}]}`) {
			return
		}
		send(`{"cmd":94008}`)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got, phases, states []string
	trace := &viewerChatTiming{started: time.Now(), id: 9, record: func(_ string, _ uint64, stage, phase, result string, _, _ time.Duration) {
		phases = append(phases, stage+"/"+phase+"/"+result)
	}}
	err := v.streamWithUpdates(ctx, viewerTestChannel, func(update viewerStreamUpdate) {
		for _, row := range update.rows {
			got = append(got, row.Text)
		}
		if update.history != "" {
			states = append(states, string(update.history))
		}
		if update.history == viewerHistoryLate {
			if !update.historyOnly || len(update.rows) != 0 {
				t.Error("late status must not carry transport or chat data")
			}
			select {
			case lateNotice <- struct{}{}:
			default:
				t.Error("repeated late notice")
			}
		}
	}, trace)
	if strings.Join(states, "/") != "pending/late/loaded" {
		t.Fatalf("unexpected history status: %q", states)
	}
	if !errors.Is(err, errViewerChatUnavailable) || strings.Join(got, "/") != "first/late history/still live" {
		t.Fatalf("late history or live reception failed: %v; %q", err, got)
	}
	if phases := strings.Join(phases, " "); !strings.Contains(phases, "history_wait/end/late") || !strings.Contains(phases, "history_decode_late/end/ok") {
		t.Fatalf("missing separate history timing: %s", phases)
	}
}

func TestViewerChatEmptyHistoryStillReceivesLive(t *testing.T) {
	v := newViewerDeadlineFixture(t, func(ws *websocket.Conn) {
		if !viewerDeadlineACK(t, ws) {
			return
		}
		for _, frame := range []string{
			`{"cmd":15101,"cid":"room_1","bdy":{"messageList":[]}}`,
			`{"cmd":15101,"bdy":{"messageList":[{"content":"ignore duplicate history","messageTypeCode":1,"messageStatusType":"NORMAL","profile":{"nickname":"viewer"}}]}}`,
			`{"cmd":93101,"bdy":[{"msg":"live","msgTypeCode":1,"msgStatusType":"NORMAL","profile":{"nickname":"viewer"}}]}`,
			`{"cmd":94008}`,
		} {
			if err := ws.WriteJSON(json.RawMessage(frame)); err != nil {
				t.Error(err)
				return
			}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var states, got []string
	v.socketDeadlines.history = 2 * time.Second
	err := v.streamWithHistory(ctx, viewerTestChannel, func(update viewerStreamUpdate) {
		if update.history != "" {
			states = append(states, string(update.history))
		}
		for _, row := range update.rows {
			got = append(got, row.Text)
		}
	})
	if !errors.Is(err, errViewerChatUnavailable) || strings.Join(states, "/") != "pending/empty" || strings.Join(got, "/") != "live" {
		t.Fatalf("empty history must not terminate or hide live chat: %v; statuses=%q, rows=%q", err, states, got)
	}
}

func TestViewerChatDeadlinesRequireValidFrames(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ack   bool
		frame string
		want  error
	}{
		{"no acknowledgement despite heartbeat", false, `{"cmd":0}`, errViewerChatTransient},
		{"unrecognized frames cannot keep connection alive", true, `{"cmd":123456}`, errViewerChatTransient},
		{"repeated history cannot keep connection alive", true, `{"cmd":15101,"bdy":{"messageList":[]}}`, errViewerChatTransient},
		{"malformed live frame ends connection", true, `{"cmd":93101,"bdy":{}}`, errViewerChatProtocol},
		{"missing history list keeps prior rows", true, `{"cmd":15101,"bdy":{}}`, errViewerChatProtocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newViewerDeadlineFixture(t, func(ws *websocket.Conn) {
				if tc.ack && !viewerDeadlineACK(t, ws) {
					return
				}
				for {
					if ws.WriteJSON(json.RawMessage(tc.frame)) != nil {
						return // The reader correctly closed or timed out.
					}
					if !tc.ack {
						var pong struct{ Cmd int }
						if ws.ReadJSON(&pong) != nil {
							return
						}
					}
					time.Sleep(20 * time.Millisecond)
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			if err := v.stream(ctx, viewerTestChannel, func([]publicCollabRow) {}); !errors.Is(err, tc.want) {
				t.Fatalf("socket termination: got %v, want %v", err, tc.want)
			}
		})
	}
}

func newViewerDeadlineFixture(t *testing.T, afterGreeting func(*websocket.Conn)) publicViewerChat {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/channels/"+viewerTestChannel+"/live-status", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"code":200,"content":{"status":"OPEN","chatChannelId":"room_1","adult":false}}`))
	})
	mux.HandleFunc("/access-token", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"code":200,"content":{"accessToken":"fixture"}}`))
	})
	mux.HandleFunc("/chat", func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		var hello struct{ Cmd int }
		if err := ws.ReadJSON(&hello); err != nil || hello.Cmd != 100 {
			t.Errorf("expected connection request: %+v, %v", hello, err)
			return
		}
		afterGreeting(ws)
		// Let the client consume a terminal frame before closing the fixture.
		_, _, _ = ws.ReadMessage()
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return publicViewerChat{http: srv.Client(), statusBase: srv.URL + "/channels/", tokenURL: srv.URL + "/access-token",
		socketDeadlines: viewerSocketDeadlines{ack: 250 * time.Millisecond, history: 90 * time.Millisecond, idle: 420 * time.Millisecond},
		dial: func(ctx context.Context, _ string) (*websocket.Conn, error) {
			ws, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/chat", nil)
			return ws, err
		},
	}
}

func viewerDeadlineACK(t *testing.T, ws *websocket.Conn) bool {
	t.Helper()
	if err := ws.WriteJSON(json.RawMessage(`{"cmd":10100,"bdy":{"sid":"test-session"}}`)); err != nil {
		t.Error(err)
		return false
	}
	var request struct{ Cmd int }
	if err := ws.ReadJSON(&request); err != nil || request.Cmd != 5101 {
		t.Errorf("expected history request: %+v, %v", request, err)
		return false
	}
	return true
}

type viewerClassificationTransport func(*http.Request) (*http.Response, error)

func (f viewerClassificationTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestViewerChatFailureClassification(t *testing.T) {
	const ordinary = `{"code":200,"content":{"status":"OPEN","chatChannelId":"room","adult":false}}`
	for _, tc := range []struct {
		name               string
		status             int
		live, token        string
		transportErr, want error
		reads              int
	}{
		{"401", 401, "", "", nil, errViewerChatUnavailable, 1},
		{"403", 403, "", "", nil, errViewerChatUnavailable, 1},
		{"302", 302, "", "", nil, errViewerChatProtocol, 1},
		{"404", 404, "", "", nil, errViewerChatProtocol, 1},
		{"429", 429, "", "", nil, errViewerChatTransient, 1},
		{"503", 503, "", "", nil, errViewerChatTransient, 1},
		{"broken transport", 0, "", "", io.ErrUnexpectedEOF, errViewerChatTransient, 1},
		{"malformed layout", 200, "{", "", nil, errViewerChatProtocol, 1},
		{"ordinary envelope token 403", 200, ordinary, `{"code":403}`, nil, errViewerChatUnavailable, 2},
		{"ordinary envelope token 503", 200, ordinary, `{"code":503}`, nil, errViewerChatTransient, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			count := 0
			client := &http.Client{Transport: viewerClassificationTransport(func(r *http.Request) (*http.Response, error) {
				count++
				if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Fatal("guest path sent credentials")
				}
				if tc.transportErr != nil {
					return nil, tc.transportErr
				}
				body := tc.live
				if count == 2 {
					body = tc.token
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			v := publicViewerChat{http: client, statusBase: "https://fixture.invalid/status/", liveBase: "https://fixture.invalid/live/", tokenURL: "https://fixture.invalid/token",
				dial: func(context.Context, string) (*websocket.Conn, error) {
					t.Fatal("failure should not reach dial")
					return nil, nil
				}}
			got := v.stream(context.Background(), strings.Repeat("a", 32), func([]publicCollabRow) { t.Fatal("unexpected rows") })
			if !errors.Is(got, tc.want) || count != tc.reads {
				t.Fatalf("err=%v requests=%d; want %v %d", got, count, tc.want, tc.reads)
			}
		})
	}
}

func TestViewerChatNormalCloseThenOfflinePreservesRows(t *testing.T) {
	var ended atomic.Bool
	v := newViewerDeadlineFixture(t, func(ws *websocket.Conn) {
		if !viewerDeadlineACK(t, ws) {
			return
		}
		row := json.RawMessage(`{"cmd":93101,"bdy":[{"msg":"last","msgTypeCode":1,"msgStatusType":"NORMAL","profile":{"nickname":"viewer"}}]}`)
		if err := ws.WriteJSON(row); err != nil {
			t.Error(err)
			return
		}
		ended.Store(true)
		if err := ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second)); err != nil {
			t.Error(err)
		}
	})
	v.roomLookup = func(context.Context, string, bool) (int, []byte, error) {
		if ended.Load() {
			return 200, []byte(`{"code":200,"content":{"status":"CLOSED","adult":false}}`), nil
		}
		return 200, []byte(`{"code":200,"content":{"status":"OPEN","chatChannelId":"room_1","adult":false}}`), nil
	}
	f := newHubFixture(t)
	f.h.stream = v.stream
	f.h.backoff = []time.Duration{0}
	f.h.offlineDelay = func(string, bool) time.Duration { return time.Hour }
	tap, _ := f.sub(t, f.scope.Owner)
	var received []publicCollabRow
	for {
		p := f.read(t, tap)
		if p.Terminal != "" {
			t.Fatalf("normal close terminated chat: %s", p.Terminal)
		}
		received = append(received, p.Rows...)
		if p.Offline {
			break
		}
	}
	if len(received) != 1 || received[0].Text != "last" {
		t.Fatalf("original subscriber lost chat: %+v", received)
	}
	second, _ := f.sub(t, f.scope.Owner)
	if p := f.read(t, second); !p.Offline || len(p.Rows) != 1 || !p.Rows[0].History || p.Rows[0].Text != "last" {
		t.Fatalf("offline subscriber lost chat: %+v", p)
	}
}

func TestViewerChatCloseAndContextClassification(t *testing.T) {
	for _, tc := range []struct {
		code int
		want error
	}{
		{websocket.CloseNormalClosure, errViewerChatTransient},
		{websocket.ClosePolicyViolation, errViewerChatUnavailable},
		{websocket.CloseProtocolError, errViewerChatProtocol},
		{websocket.CloseAbnormalClosure, errViewerChatTransient},
		{websocket.CloseServiceRestart, errViewerChatTransient},
	} {
		if got := viewerTransportError(context.Background(), &websocket.CloseError{Code: tc.code}); !errors.Is(got, tc.want) {
			t.Fatalf("close code %d: %v", tc.code, got)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := viewerTransportError(ctx, io.EOF); !errors.Is(got, context.Canceled) {
		t.Fatal(got)
	}
	ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if got := viewerHTTPError(ctx, 503); !errors.Is(got, context.DeadlineExceeded) {
		t.Fatal(got)
	}
	if got := viewerTransportError(context.Background(), context.DeadlineExceeded); !errors.Is(got, errViewerChatTransient) {
		t.Fatal(got)
	}
}

func TestViewerChatAuthorEvidenceStaysPrivate(t *testing.T) {
	const opaque = "0123456789abcdef0123456789abcdef"
	const other = "1123456789abcdef0123456789abcdef"
	row := func(uid, embedded, sentAt string) string {
		return `{"uid":` + uid + `,"msg":"same","msgTime":` + sentAt + `,"msgTypeCode":1,"msgStatusType":"NORMAL","profile":` + embedded + `}`
	}
	profile := func(raw string) string { return `{"nickname":"viewer","userIdHash":` + raw + `}` }
	quoted := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	arr := `[` + strings.Join([]string{
		row(quoted(strings.ToUpper(opaque)), profile("null"), "123"),
		row("null", quoted(profile(quoted(opaque))), "123"),
		row(quoted(opaque), profile(quoted(other)), "123"),
		row(quoted(opaque), profile(quoted(opaque)), "0"),
		row("[]", profile("[]"), "123"),
	}, ",") + `]`
	rows, err := decodePublicViewerRows("channel", "room_1", json.RawMessage(arr), false)
	if err != nil || len(rows) != 5 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	for i, want := range []string{opaque, opaque, "", "", ""} {
		if rows[i].viewerAuthor != want {
			t.Fatalf("row %d identity does not match validation", i)
		}
	}
	data, err := json.Marshal(rows)
	if err != nil || strings.Contains(string(data), opaque) || strings.Contains(string(data), other) {
		t.Fatal("private author leaked past the row display format")
	}
	seen := map[viewerReplayKey]int{viewerKey(rows[0]): 1}
	var remember map[viewerReplayKey]int
	first := dedupeViewerReplay(rows, seen, &remember)
	if len(first) != 4 || first[2].SentAt != 0 {
		t.Fatalf("exact replay multiplicity or unknown time changed")
	}
}

func TestViewerChatRoomResolution(t *testing.T) {
	const open = `{"code":200,"content":{"status":"OPEN","adult":false,"chatChannelId":"current-room"}}`
	for _, tc := range []struct {
		name   string
		first  string
		detail string
		room   string
		want   error
	}{
		{"fast", open, "", "current-room", nil},
		{"missing room", `{"code":200,"content":{"status":"OPEN","adult":false}}`, open, "current-room", nil},
		{"missing adult", `{"code":200,"content":{"status":"OPEN","chatChannelId":"other"}}`, open, "current-room", nil},
		{"detail denies", `{"code":200,"content":{}}`, `{"code":200,"content":{"status":"OPEN","adult":true,"chatChannelId":"other"}}`, "", errViewerChatUnavailable},
		{"detail incomplete", `{"code":200,"content":{}}`, `{"code":200,"content":{"status":"OPEN","chatChannelId":"other"}}`, "", errViewerChatProtocol},
		{"close", `{"code":200,"content":{"status":"CLOSE"}}`, "", "", errViewerChatOffline},
		{"closed", `{"code":200,"content":{"status":"CLOSED","adult":false}}`, "", "", errViewerChatOffline},
		{"unknown", `{"code":200,"content":{"status":"SUSPENDED"}}`, "", "", errViewerChatUnavailable},
		{"closed active public", `{"code":200,"content":{"status":"CLOSED","adult":false,"chatActive":true,"chatChannelId":"current-room"}}`, "", "current-room", nil},
		{"closed inactive", `{"code":200,"content":{"status":"CLOSE","adult":false,"chatActive":false,"chatChannelId":"current-room"}}`, "", "", errViewerChatOffline},
		{"closed missing active", `{"code":200,"content":{"status":"CLOSED","adult":false,"chatChannelId":"old"}}`, "", "", errViewerChatOffline},
		{"closed missing adult", `{"code":200,"content":{"status":"CLOSE","chatActive":true,"chatChannelId":"old"}}`, "", "", errViewerChatOffline},
		{"closed invalid room", `{"code":200,"content":{"status":"CLOSE","adult":false,"chatActive":true,"chatChannelId":"bad room"}}`, "", "", errViewerChatOffline},
		{"closed active adult", `{"code":200,"content":{"status":"CLOSE","adult":true,"chatActive":true,"chatChannelId":"room"}}`, "", "", errViewerChatUnavailable},
		{"closed and adult", `{"code":200,"content":{"status":"CLOSED","adult":true}}`, "", "", errViewerChatUnavailable},
		{"adult", `{"code":200,"content":{"adult":true}}`, "", "", errViewerChatUnavailable},
		{"denied", `{"code":403}`, "", "", errViewerChatUnavailable},
		{"rate limited", `{"code":429}`, "", "", errViewerChatTransient},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var path []string
			var deadline time.Time
			start := time.Now()
			client := &http.Client{Transport: viewerClassificationTransport(func(r *http.Request) (*http.Response, error) {
				path = append(path, r.URL.Path)
				end, ok := r.Context().Deadline()
				if !ok || end.After(start.Add(1600*time.Millisecond)) || (!deadline.IsZero() && !deadline.Equal(end)) {
					t.Fatal("metadata requests must share a single deadline")
				}
				deadline = end
				if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Fatal("guest credentials unexpectedly set")
				}
				body := tc.first
				if len(path) > 1 {
					body = tc.detail
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			v := publicViewerChat{http: client, statusBase: "https://fixture.invalid/poll/", liveBase: "https://fixture.invalid/detail/"}
			room, err := v.resolveRoom(context.Background(), viewerTestChannel)
			wantPath := "/poll/" + viewerTestChannel + "/live-status"
			if tc.detail != "" {
				wantPath += ",/detail/" + viewerTestChannel + "/live-detail"
			}
			if room != tc.room || !errors.Is(err, tc.want) || strings.Join(path, ",") != wantPath {
				t.Fatalf("room=%q err=%v requests=%v", room, err, path)
			}
		})
	}
}

func TestViewerChatBoundedMetadataTimeout(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(strconv.FormatBool(partial), func(t *testing.T) {
			var requests int
			client := &http.Client{Transport: viewerClassificationTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				if partial && requests == 1 {
					const body = `{"code":200,"content":{"status":"OPEN","adult":false}}`
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
				}
				<-r.Context().Done()
				return nil, r.Context().Err()
			})}
			v := publicViewerChat{http: client, statusBase: "https://fixture.invalid/poll/", liveBase: "https://fixture.invalid/detail/"}
			start := time.Now()
			room, err := v.resolveRoom(context.Background(), viewerTestChannel)
			if took := time.Since(start); room != "" || !errors.Is(err, errViewerChatTransient) || took < 1250*time.Millisecond || took > 2300*time.Millisecond {
				t.Fatalf("metadata: room=%q err=%v time=%s", room, err, took)
			}
			if (requests == 2) != partial {
				t.Fatalf("unexpected request count after deadline: %d", requests)
			}
		})
	}
}

func TestDecodePublicViewerRowsEmojis(t *testing.T) {
	liveRaw := json.RawMessage(`[
		{
			"msg": "hi {:sub_1:} {:bad_1:}",
			"msgTime": 1763456789001,
			"msgTypeCode": 1,
			"msgStatusType": "NORMAL",
			"profile": {"nickname": "viewer"},
			"extras": "{\"emojis\":{\"sub_1\":\"https://ssl.pstatic.net/static/nng/glive/icon/sub_1.png?type=f60_60\",\"bad_1\":\"https://evil.example/a.png\",\"unused\":\"https://ssl.pstatic.net/static/nng/glive/icon/unused.png\"}}"
		},
		{
			"msg": "empty extras",
			"msgTime": 1763456789002,
			"msgTypeCode": 1,
			"msgStatusType": "NORMAL",
			"profile": {"nickname": "viewer2"},
			"extras": "{\"emojis\":\"\"}"
		}
	]`)
	liveRows, err := decodePublicViewerRows(viewerTestChannel, "room_1", liveRaw, false)
	if err != nil || len(liveRows) != 2 {
		t.Fatalf("live decode failed: len=%d err=%v", len(liveRows), err)
	}
	if len(liveRows[0].Emojis) != 1 || liveRows[0].Emojis["sub_1"] != "https://ssl.pstatic.net/static/nng/glive/icon/sub_1.png?type=f60_60" {
		t.Fatalf("unexpected live emojis: %+v", liveRows[0].Emojis)
	}
	if liveRows[1].Emojis != nil {
		t.Fatalf("expected nil emojis for empty string, got %+v", liveRows[1].Emojis)
	}

	histRaw := json.RawMessage(`{"messageList":[
		{
			"content": "old {:hist_ok:}",
			"messageTime": 1763456788000,
			"messageTypeCode": 1,
			"messageStatusType": "NORMAL",
			"profile": "{\"nickname\":\"other\"}",
			"extras": {"emojis": {"hist_ok": "https://nng-phinf.pstatic.net/emoji/hist_ok.gif"}}
		}
	]}`)
	histRows, err := decodePublicViewerRows(viewerTestChannel, "room_1", histRaw, true)
	if err != nil || len(histRows) != 1 {
		t.Fatalf("history decode failed: len=%d err=%v", len(histRows), err)
	}
	if len(histRows[0].Emojis) != 1 || histRows[0].Emojis["hist_ok"] != "https://nng-phinf.pstatic.net/emoji/hist_ok.gif" {
		t.Fatalf("unexpected history emojis: %+v", histRows[0].Emojis)
	}
}
