package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDisplayedChannelRequired(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected upstream request", r.URL.Path) }))
	defer upstream.Close()
	s := newTestServer(t, func(cfg *ServerConfig) { cfg.ChzzkAPIBaseURL = upstream.URL })
	setupIsolatedConfig(t, s, "channel-b")
	for _, handler := range []http.HandlerFunc{s.handleChzzkStreamingUrlsGet, s.handleChzzkStreamKeyPut, s.handleChzzkDonationTestPost, s.handleChzzkRemotePartyLeavePost} {
		for _, channel := range []string{"", "channel-a"} {
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"partyNo":123}`))
			r.Header.Set("X-ChzzkDock-Channel", channel)
			w := httptest.NewRecorder()
			handler(w, r)
			if w.Code != http.StatusConflict {
				t.Fatalf("channel %q: got %d", channel, w.Code)
			}
		}
	}
}

func TestBroadcastStudioMerge(t *testing.T) {
	for _, tc := range []struct {
		title string
		code  int
	}{{"old", 200}, {"studio", 409}} {
		s := newTestServer(t)
		writes := 0
		session := broadcastChannelSession{channel: "channel-a", current: func() bool { return true },
			request: func(_ context.Context, method, path string, body io.Reader, _ string) (int, []byte, error) {
				if method == http.MethodGet {
					return 200, []byte(fmt.Sprintf(`{"content":{"defaultLiveTitle":%q,"adult":true,"paidPromotion":true,"category":{"categoryId":"game","categoryType":"GAME"}}}`, tc.title)), nil
				}
				writes++
				var sent map[string]any
				if err := json.NewDecoder(body).Decode(&sent); err != nil || sent["adult"] != true || sent["paidPromotion"] != true || sent["defaultLiveTitle"] != "new" || sent["liveCategory"] != "game" || sent["changes"] != nil {
					t.Fatalf("unexpected update %v: %v", sent, err)
				}
				return 200, []byte(`{"content":{}}`), nil
			}}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"expected":{"defaultLiveTitle":"old"},"changes":{"defaultLiveTitle":"new"}}`))
		s.serveChzzkBroadcastPut(w, r, session)
		if w.Code != tc.code || (writes == 1) != (tc.code == 200) {
			t.Fatalf("got %d, writes=%d", w.Code, writes)
		}
	}
}

func TestSubscriptionFailurePreservesOtherDonationSettings(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/donations/setting") {
			_, _ = io.WriteString(w, `{"content":{"chatDonationActive":true,"videoDonationActive":false,"missionDonationActive":true}}`)
			return
		}
		w.WriteHeader(502)
	}))
	defer upstream.Close()
	s := newTestServer(t, func(cfg *ServerConfig) { cfg.ChzzkAPIBaseURL = upstream.URL })
	setupIsolatedConfig(t, s, "channel-a")
	settings, err := s.fetchDonationsFromChzzk("channel-a")
	if err != nil || !settings.SubscriptionUnavailable || !settings.Chat || settings.Video || !settings.Mission {
		t.Fatalf("got %+v, %v", settings, err)
	}
}

func TestDonationReadFailureAfterSave(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(502)
	}))
	defer upstream.Close()
	s := newTestServer(t, func(cfg *ServerConfig) { cfg.ChzzkAPIBaseURL = upstream.URL })
	setupIsolatedConfig(t, s, "channel-a")
	w := httptest.NewRecorder()
	s.handleChzzkDonationToggle("chat")(w, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"enabled":true}`)))
	var result map[string]bool
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result["refreshFailed"] || !result["chat"] {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}

func TestBroadcastAccountGeneration(t *testing.T) {
	const originalGeneration = 20
	const target = "/manage/v1/channels/account-a/live-setting/normal"
	for _, tc := range []struct {
		name       string
		method     string
		generation uint64
		staleAt    int
		dropsError bool
		wantCalls  int
		wantStatus int
		wantEvent  bool
	}{
		{"stale before first request", http.MethodPut, originalGeneration, -1, false, 0, http.StatusConflict, false},
		{"same channel old revision after A-B-A", http.MethodPut, originalGeneration + 2, 0, false, 0, http.StatusConflict, false},
		{"changed during GET", http.MethodGet, originalGeneration, 1, false, 1, http.StatusConflict, false},
		{"changed during PUT", http.MethodPut, originalGeneration, 1, false, 1, http.StatusConflict, false},
		{"changed before drops retry", http.MethodPut, originalGeneration, 1, true, 1, http.StatusConflict, false},
		{"changed during drops retry", http.MethodPut, originalGeneration, 2, true, 2, http.StatusConflict, false},
		{"valid GET after switch has new revision", http.MethodGet, originalGeneration + 1, 0, false, 1, http.StatusOK, false},
		{"valid PUT emits guarded event", http.MethodPut, originalGeneration, 0, false, 1, http.StatusOK, true},
		{"unchanged account can retry drops", http.MethodPut, originalGeneration, 0, true, 2, http.StatusOK, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			originalRevision := fmt.Sprintf("%s:7", s.broadcastSettingsEpoch)
			s.broadcastSettingsAccountGeneration, s.broadcastSettingsSequence, s.broadcastSettingsRevision = originalGeneration, 7, originalRevision
			events := make(chan dockEvent, 1)
			s.dockEventsMu.Lock()
			s.dockEventSubs[events] = false
			s.dockEventsMu.Unlock()
			t.Cleanup(func() {
				s.dockEventsMu.Lock()
				delete(s.dockEventSubs, events)
				s.dockEventsMu.Unlock()
			})
			isCurrent := tc.staleAt != -1
			calls := 0
			session := broadcastChannelSession{
				channel: "account-a", generation: tc.generation,
				current: func() bool { return isCurrent },
				request: func(_ context.Context, method, path string, body io.Reader, contentType string) (int, []byte, error) {
					calls++
					if method != tc.method || path != target {
						t.Fatalf("request changed identity: %s %s", method, path)
					}
					if method == http.MethodPut {
						if body == nil || contentType != "application/json" {
							t.Fatalf("invalid PUT body/content type")
						}
						var payload map[string]any
						if err := json.NewDecoder(body).Decode(&payload); err != nil || payload["defaultLiveTitle"] != "draft" {
							t.Fatalf("draft not preserved: %v, %v", payload, err)
						}
						if drops, ok := payload["dropsCampaignNo"]; !ok || (calls == 1 && drops != float64(12)) || (calls == 2 && drops != nil) {
							t.Fatalf("unexpected drops payload on attempt %d: %v", calls, payload)
						}
					} else if body != nil || contentType != "" {
						t.Fatalf("unexpected GET body/content type")
					}
					if calls == tc.staleAt {
						isCurrent = false
					}
					if tc.dropsError && calls == 1 {
						return http.StatusBadRequest, []byte("{\"message\":\"\ub4dc\ub86d\uc2a4\"}"), nil
					}
					return http.StatusOK, []byte("{\"content\":{\"defaultLiveTitle\":\"draft\"}}"), nil
				},
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequest(tc.method, "/chzzkdock/broadcast", strings.NewReader("{\"defaultLiveTitle\":\"draft\",\"dropsCampaignNo\":12}"))
			r.Header.Set("X-ChzzkDock-Revision", originalRevision)
			r.Header.Set("X-ChzzkDock-Request-ID", "test-request")
			if tc.method == http.MethodGet {
				s.serveChzzkBroadcastGet(w, r, session)
			} else {
				s.serveChzzkBroadcastPut(w, r, session)
			}
			if w.Code != tc.wantStatus || calls != tc.wantCalls {
				t.Fatalf("status/calls = %d/%d, want %d/%d", w.Code, calls, tc.wantStatus, tc.wantCalls)
			}
			if tc.wantStatus == http.StatusConflict && w.Header().Get("X-ChzzkDock-Revision") != "" {
				t.Fatal("stale request returned a revision")
			}
			if tc.wantStatus == http.StatusOK {
				revision := w.Header().Get("X-ChzzkDock-Revision")
				if revision == originalRevision || !strings.HasPrefix(revision, s.broadcastSettingsEpoch+":") {
					t.Fatalf("invalid revision %q", revision)
				}
				if got := w.Header().Get("X-ChzzkDock-Fallback"); (got == "drops_disabled") != tc.dropsError {
					t.Fatalf("wrong fallback header: %q", got)
				}
			}
			select {
			case event := <-events:
				if !tc.wantEvent || event.name != "broadcast-updated" || event.current == nil || !event.current() {
					t.Fatalf("unexpected or unguarded event: %s", event.data)
				}
				if !strings.Contains(event.data, "\"_dockChannelId\":\"account-a\"") ||
					!strings.Contains(event.data, "\"_dockRequestId\":\"test-request\"") {
					t.Fatalf("event lost account/request identity: %s", event.data)
				}
				isCurrent = false
				if event.current() {
					t.Fatal("already queued event survived account change")
				}
			default:
				if tc.wantEvent {
					t.Fatal("successful update did not emit an event")
				}
			}
		})
	}
}

func TestRevenueSummaryRequestedMonth(t *testing.T) {
	for _, test := range []struct {
		label, body string
		want        bool
	}{
		{"empty", "{\"summaryList\":[]}", true},
		{"missing", "{}", false},
		{"null list", "{\"summaryList\":null}", false},
		{"null row", "{\"summaryList\":[null]}", false},
		{"object row required", "{\"summaryList\":[[]]}", false},
		{"multiple rows", "{\"summaryList\":[{},{}]}", false},
		{"scoped untagged row", "{\"summaryList\":[{\"unchanged\":9}],\"extra\":true}", true},
		{"numeric", "{\"summaryList\":[{\"yearMonth\":202612}]}", true},
		{"plain text", "{\"summaryList\":[{\"yearMonth\":\"202612\"}]}", true},
		{"hyphenated", "{\"summaryList\":[{\"yearMonth\":\"2026-12\"}]}", true},
		{"pair", "{\"summaryList\":[{\"yearMonth\":[2026,\"12\"]}]}", true},
		{"wrong month", "{\"summaryList\":[{\"yearMonth\":\"2026-11\"}]}", false},
		{"invalid pair", "{\"summaryList\":[{\"yearMonth\":[2026,12,1]}]}", false},
	} {
		t.Run(test.label, func(t *testing.T) {
			if got := validRevenueSummaryMonth([]byte(test.body), "202612"); got != test.want {
				t.Fatalf("valid = %v, want %v", got, test.want)
			}
		})
	}
	if !validRevenueSummaryMonth([]byte("{\"summaryList\":[{\"yearMonth\":[2026,1]}]}"), "202601") {
		t.Fatal("one-digit numeric month rejected")
	}
}

func TestDonationBoardAccountGeneration(t *testing.T) {
	const originalGeneration = 30
	const target = "/manage/v1/channels/account-a/live-setting/normal"
	liveGet := `{"content":{"defaultLiveTitle":"live","watchParty":{"watchPartyNo":55,"donationBoardInfo":{"message":"old"}}}}`
	for _, tc := range []struct {
		name       string
		staleAt    int
		wantCalls  int
		wantStatus int
		wantEvent  bool
	}{
		{"stale before GET", -1, 0, http.StatusConflict, false},
		{"switched during GET", 1, 1, http.StatusConflict, false},
		{"switched during PUT", 2, 2, http.StatusConflict, false},
		{"valid PUT emits guarded event", 0, 2, http.StatusOK, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			originalRevision := fmt.Sprintf("%s:9", s.broadcastSettingsEpoch)
			s.broadcastSettingsAccountGeneration, s.broadcastSettingsSequence, s.broadcastSettingsRevision = originalGeneration, 9, originalRevision
			events := make(chan dockEvent, 1)
			s.dockEventsMu.Lock()
			s.dockEventSubs[events] = false
			s.dockEventsMu.Unlock()
			t.Cleanup(func() {
				s.dockEventsMu.Lock()
				delete(s.dockEventSubs, events)
				s.dockEventsMu.Unlock()
			})
			isCurrent := tc.staleAt != -1
			calls := 0
			session := broadcastChannelSession{
				channel: "account-a", generation: originalGeneration,
				current: func() bool { return isCurrent },
				request: func(_ context.Context, method, path string, _ io.Reader, _ string) (int, []byte, error) {
					calls++
					if path != target {
						t.Fatalf("unexpected path: %s", path)
					}
					if calls == tc.staleAt {
						isCurrent = false
					}
					if method == http.MethodGet {
						return http.StatusOK, []byte(liveGet), nil
					}
					return http.StatusOK, []byte(`{"content":{}}`), nil
				},
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPut, "/chzzkdock/donation-board", strings.NewReader(`{"message":"hello","watchPartyNo":55}`))
			r.Header.Set("X-ChzzkDock-Channel", "account-a")
			s.serveDonationBoardPut(w, r, session)
			if w.Code != tc.wantStatus || calls != tc.wantCalls {
				t.Fatalf("status/calls=%d/%d want %d/%d", w.Code, calls, tc.wantStatus, tc.wantCalls)
			}
			select {
			case ev := <-events:
				if !tc.wantEvent || ev.current == nil || !ev.current() {
					t.Fatalf("unexpected event: %+v", ev)
				}
				isCurrent = false
				if ev.current() {
					t.Fatal("queued event survived account switch")
				}
			default:
				if tc.wantEvent {
					t.Fatal("expected broadcast-updated event")
				}
			}
		})
	}
}

func TestSubscriptionEligibilityDistinguishesUnsupportedFromFailure(t *testing.T) {
	for _, tc := range []struct {
		name, grade     string
		available       *bool
		wantUnsupported bool
	}{
		{"rookie", "ROOKIE", nil, true}, {"profile false", "", new(bool), true}, {"unknown", "", nil, false}, {"pro", "PRO", new(bool), false}, {"challenger", "CHALLENGER", nil, false}, {"partner", "PARTNER", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/donations/setting"):
					io.WriteString(w, `{"content":{"chatDonationActive":true,"videoDonationActive":true,"missionDonationActive":false}}`)
				case strings.HasSuffix(r.URL.Path, "/donations/subscription-alert-setting"):
					calls++
					w.WriteHeader(502)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer upstream.Close()
			s := newTestServer(t, func(cfg *ServerConfig) { cfg.ChzzkAPIBaseURL = upstream.URL; cfg.HTTPClient = upstream.Client() })
			setupIsolatedConfig(t, s, "channel-a")
			_, generation := s.dockAccountSnapshot()
			if !s.rememberSubscriptionCapability("channel-a", generation, tc.available, tc.grade) {
				t.Fatal("capability scope rejected")
			}
			d, err := s.fetchDonationsFromChzzk("channel-a")
			if err != nil || d.SubscriptionUnsupported != tc.wantUnsupported || d.SubscriptionUnavailable == tc.wantUnsupported || (calls == 0) != tc.wantUnsupported {
				t.Fatalf("unexpected result %+v calls=%d", d, calls)
			}
			if tc.wantUnsupported {
				r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"enabled":true}`))
				r.Header.Set("X-ChzzkDock-Channel", "channel-a")
				w := httptest.NewRecorder()
				s.handleChzzkDonationToggle("subscription")(w, r)
				if w.Code != 403 || calls != 0 {
					t.Fatal("unsupported mutation reached upstream")
				}
			}
			s.SetCachedActiveChannelId("channel-b")
			s.SetCachedActiveChannelId("channel-a")
			if s.subscriptionUnsupported("channel-a") || s.rememberSubscriptionCapability("channel-a", generation, tc.available, tc.grade) {
				t.Fatal("old eligibility restored after account switch")
			}
		})
	}
}

func TestSubscriptionProfileUnknownIsNotFalse(t *testing.T) {
	for _, raw := range []string{`{"content":{"channelId":"channel-a"}}`, `{"content":{"channelId":"channel-a","subscriptionAvailability":false}}`} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, raw) }))
		s := newTestServer(t, func(cfg *ServerConfig) { cfg.ChzzkAPIBaseURL = upstream.URL; cfg.HTTPClient = upstream.Client() })
		p, err := s.fetchChannelProfileFromChzzk("channel-a")
		upstream.Close()
		if err != nil || ((p.SubscriptionAvailable == nil) != !strings.Contains(raw, "subscriptionAvailability")) {
			t.Fatal("missing capability treated as explicit false")
		}
	}
}
