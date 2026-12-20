package app

import (
	"chzzk-dock/core"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDonationDetailGuard(t *testing.T) {
	setupIsolatedConfig(t, "demo")
	old := chzzkApiBaseURL
	defer func() { chzzkApiBaseURL = old }()

	for _, tc := range []struct {
		endpoint, method string
		handler          http.HandlerFunc
	}{
		{"chat-setting", "PUT", handleChzzkDonationDetailChatPut},
		{"video-setting", "PUT", handleChzzkDonationDetailVideoPut},
		{"mission/setting", "PUT", handleChzzkDonationDetailMissionPut},
		{"subscription-alert-setting", "PATCH", handleChzzkDonationDetailSubscriptionPatch},
	} {
		t.Run(tc.endpoint, func(t *testing.T) {
			var calls atomic.Int32
			stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/manage/v1/channels/demo/donations/"+tc.endpoint {
					t.Errorf("path %q", r.URL.Path)
				}
				switch calls.Add(1) {
				case 1:
					if r.Method != "GET" {
						t.Errorf("first request %s", r.Method)
					}
					fmt.Fprint(w, `{"content":{"keep":true,"amount":1}}`)
				case 2:
					var got map[string]any
					if r.Method != tc.method || json.NewDecoder(r.Body).Decode(&got) != nil || got["keep"] != true || got["amount"] != float64(3) || (tc.endpoint == "mission/setting" && got["channelId"] != "demo") {
						t.Errorf("unexpected write %s %v", r.Method, got)
					}
					fmt.Fprint(w, `{"saved":true}`)
				default:
					t.Error("unexpected upstream request")
				}
			}))
			defer stub.Close()
			chzzkApiBaseURL = stub.URL
			for _, req := range []struct {
				channel, body string
				code          int
				msg           string
			}{
				{"other", "{", 409, "계정이 변경되었습니다."},
				{"demo", "{", 400, "잘못된 요청 형식입니다."},
				{"demo", `{"amount":3}`, 200, `{"saved":true}`},
			} {
				w := httptest.NewRecorder()
				r := httptest.NewRequest(tc.method, "/", strings.NewReader(req.body))
				r.Header.Set("X-ChzzkDock-Channel", req.channel)
				tc.handler(w, r)
				if w.Code != req.code || !strings.Contains(w.Body.String(), req.msg) {
					t.Errorf("want %d %q; got %d %s", req.code, req.msg, w.Code, w.Body.String())
				}
				if req.code != 200 && calls.Load() != 0 {
					t.Fatal("invalid input reached upstream")
				}
			}
			if calls.Load() != 2 {
				t.Errorf("got %d requests instead of two", calls.Load())
			}
		})
	}
}

func TestPartyEndVerificationAndLock(t *testing.T) {
	channelID := "chan_1234567890abcdef"
	setupIsolatedConfig(t, channelID)

	oldBase := chzzkApiBaseURL
	oldClient := httpClient
	t.Cleanup(func() {
		chzzkApiBaseURL = oldBase
		httpClient = oldClient
	})

	var currentStatus atomic.Value
	currentStatus.Store("PLAYING")
	var donationState atomic.Value
	donationState.Store("OFF")
	var finishCalls atomic.Int32
	var renewCalls atomic.Int32
	var finishStatus atomic.Int32
	finishStatus.Store(http.StatusOK)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/party"):
			st := currentStatus.Load().(string)
			_, _ = w.Write([]byte(`{"code":200,"content":{"participating":true,"info":{"partyNo":42,"status":"` + st + `","isHost":true,"host":{"channelId":"` + channelID + `","partyMemberNo":1},"guests":[]}}}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/parties/42/donation/status"):
			st := donationState.Load().(string)
			_, _ = w.Write([]byte(`{"code":200,"content":{"donationDisplayStatus":"` + st + `","partyDonationSettingNo":8}}`))
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/party/finish"):
			finishCalls.Add(1)
			code := int(finishStatus.Load())
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"code":` + http.StatusText(code) + `}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/party/renew"):
			renewCalls.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"code":200}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	chzzkApiBaseURL = upstream.URL
	httpClient = upstream.Client()

	postEnd := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/chzzkdock/remote/party/end", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		handleChzzkRemotePartyEndPost(w, req)
		return w
	}

	// 1. Missing/invalid fields -> 400
	if w := postEnd(`{"status":"PLAYING"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing channelId/partyNo, got %d", w.Code)
	}

	// 2. Wrong partyNo -> 409 without calling finish/renew
	if w := postEnd(`{"channelId":"` + channelID + `","partyNo":99,"status":"PLAYING"}`); w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for mismatched partyNo, got %d", w.Code)
	}
	if finishCalls.Load() != 0 || renewCalls.Load() != 0 {
		t.Fatal("must not call finish or renew when partyNo mismatches")
	}

	// 3. Channel mutation lock active -> 409 without calling upstream
	release, ok := core.BeginPartyMutation(channelID)
	if !ok {
		t.Fatal("failed to acquire test mutation lock")
	}
	wLocked := postEnd(`{"channelId":"` + channelID + `","partyNo":42,"status":"PLAYING"}`)
	release()
	if wLocked.Code != http.StatusConflict {
		t.Fatalf("expected 409 when mutation lock is held, got %d", wLocked.Code)
	}

	// Active donations and pending distributions must not call finish or renew.
	for _, state := range []string{"IN_PROGRESS", "IN_PROGRESS_EMPTY_DONATION", "DISTRIBUTION_REQUIRED", "UNKNOWN"} {
		donationState.Store(state)
		want := http.StatusConflict
		if state == "UNKNOWN" {
			want = http.StatusBadGateway
		}
		w := postEnd(`{"channelId":"` + channelID + `","partyNo":42,"status":"PLAYING"}`)
		if w.Code != want || finishCalls.Load() != 0 || renewCalls.Load() != 0 {
			t.Fatalf("state=%s status=%d want=%d finish=%d renew=%d", state, w.Code, want, finishCalls.Load(), renewCalls.Load())
		}
	}
	donationState.Store("OFF")

	// 4. finish failure (409) must NOT fall back to renew
	finishStatus.Store(http.StatusConflict)
	wNoFallback := postEnd(`{"channelId":"` + channelID + `","partyNo":42,"status":"PLAYING"}`)
	if wNoFallback.Code != http.StatusConflict {
		t.Fatalf("expected 409 from finish failure, got %d", wNoFallback.Code)
	}
	if finishCalls.Load() != 1 || renewCalls.Load() != 0 {
		t.Fatalf("expected 1 finish and 0 renew calls, got finish=%d renew=%d", finishCalls.Load(), renewCalls.Load())
	}

	donationState.Store("DISTRIBUTION_CONFIRMED")
	finishStatus.Store(http.StatusOK)
	wSettled := postEnd(`{"channelId":"` + channelID + `","partyNo":42,"status":"PLAYING"}`)
	if wSettled.Code != http.StatusOK || finishCalls.Load() != 2 {
		t.Fatalf("settled party should finish: status=%d finish=%d", wSettled.Code, finishCalls.Load())
	}

	// 5. WAITING status calls renew even without a usable donation state
	donationState.Store("UNKNOWN")
	currentStatus.Store("WAITING")
	wRenew := postEnd(`{"channelId":"` + channelID + `","partyNo":42,"status":"WAITING"}`)
	if wRenew.Code != http.StatusOK || renewCalls.Load() != 1 {
		t.Fatalf("expected 200 and 1 renew call, got status=%d renew=%d", wRenew.Code, renewCalls.Load())
	}
}
