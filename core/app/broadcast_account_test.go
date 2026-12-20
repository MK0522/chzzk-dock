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
			initialGeneration, initialSequence, initialRevision := broadcastSettingsAccountGeneration, broadcastSettingsSequence, broadcastSettingsRevision
			originalRevision := fmt.Sprintf("%s:7", broadcastSettingsEpoch)
			broadcastSettingsAccountGeneration, broadcastSettingsSequence, broadcastSettingsRevision = originalGeneration, 7, originalRevision
			t.Cleanup(func() {
				broadcastSettingsAccountGeneration, broadcastSettingsSequence, broadcastSettingsRevision = initialGeneration, initialSequence, initialRevision
			})
			events := make(chan dockEvent, 1)
			dockEventsMu.Lock()
			dockEventSubs[events] = false
			dockEventsMu.Unlock()
			t.Cleanup(func() {
				dockEventsMu.Lock()
				delete(dockEventSubs, events)
				dockEventsMu.Unlock()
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
				serveChzzkBroadcastGet(w, r, session)
			} else {
				serveChzzkBroadcastPut(w, r, session)
			}
			if w.Code != tc.wantStatus || calls != tc.wantCalls {
				t.Fatalf("status/calls = %d/%d, want %d/%d", w.Code, calls, tc.wantStatus, tc.wantCalls)
			}
			if tc.wantStatus == http.StatusConflict && w.Header().Get("X-ChzzkDock-Revision") != "" {
				t.Fatal("stale request returned a revision")
			}
			if tc.wantStatus == http.StatusOK {
				revision := w.Header().Get("X-ChzzkDock-Revision")
				if revision == originalRevision || !strings.HasPrefix(revision, broadcastSettingsEpoch+":") {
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
