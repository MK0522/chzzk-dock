package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"chzzk-dock/core"
)

func TestDeckManagementContracts(t *testing.T) {
	const cid = "fixture-channel-alpha"
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("CHZZK_CRED_TARGET", "ChzzkDockManagementFixture/"+filepath.Base(t.TempDir())+"/"+filepath.Base(filepath.Dir(t.TempDir())))
	target := core.GetTargetName()
	if !core.CredWriteSessions(target, []core.SessionToken{{NidAut: "fixture-management-a", NidSes: "fixture-management-b"}}) {
		t.Fatal("isolated fixture unavailable")
	}

	t.Cleanup(func() { core.CredDelete(target); core.InvalidateConfigCache(); SetCachedActiveChannelId("") })
	core.InvalidateConfigCache()
	SetCachedActiveChannelId(cid)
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
			before := chzzkApiBaseURL
			chzzkApiBaseURL = upstream.URL
			defer func() { chzzkApiBaseURL = before }()
			r := httptest.NewRequest(tc.method, "http://127.0.0.1/chzzkdock/"+tc.route, strings.NewReader(tc.payload))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Requested-With", "ChzzkDock")
			r.Header.Set("X-ChzzkDock-Channel", tc.header)
			w := httptest.NewRecorder()
			buildRouter().ServeHTTP(w, r)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) || seen != len(tc.calls) {
				t.Fatalf("status=%d want=%d body=%q calls=%d want=%d", w.Code, tc.status, w.Body.String(), seen, len(tc.calls))
			}
		})
	}
	t.Run("deck rejects HTTP-200 response with malformed envelope code", func(t *testing.T) {
		ttl := core.DeckLive{}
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
			result := ttl.Run(context.Background(), core.DeckCommand{Action: "chat.emoji", Enabled: &no, ChannelID: cid}, cid, request, func() bool { return true })
			s := ttl.Snapshot(cid)
			if result != "unconfirmed" || s.EmojiOnly != nil || s.SlowSec != nil {
				t.Fatalf("bad response accepted: %s %+v", result, s)
			}
		}
	})
}
