package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestChatPolicyVerificationFlow(t *testing.T) {
	const c = "fixture-account"
	const rulePath = "/manage/v1/channels/" + c + "/chat-rules"
	const old = "{\"code\":200,\"content\":{\"channelId\":\"fixture-account\",\"rule\":\"old\"}}"
	const latest = "{\"code\":200,\"content\":{\"channelId\":\"fixture-account\",\"rule\":\"new\\r\\nrule\"}}"
	newRule, previous, stale := "new\nrule", "old", "stale form"
	for _, test := range []struct {
		name      string
		edit      policyEdit
		post      string
		writeErr  error
		staleAt   int
		wantCalls []string
		wantCode  int
		wantEvent bool
	}{
		{"verified", policyEdit{Rule: &newRule, Previous: &previous}, latest, nil, 0, []string{"GET", "PUT", "GET"}, 200, true},
		{"acknowledged but unchanged", policyEdit{Rule: &newRule, Previous: &previous}, old, nil, 0, []string{"GET", "PUT", "GET"}, 502, true},
		{"ambiguous timeout, state matches, no success claim", policyEdit{Rule: &newRule, Previous: &previous}, latest, errors.New("mock timeout"), 0, []string{"GET", "PUT", "GET"}, 502, true},
		{"failed follow-up", policyEdit{Rule: &newRule, Previous: &previous}, "invalid", nil, 0, []string{"GET", "PUT", "GET"}, 502, false},
		{"stale draft rejected", policyEdit{Rule: &newRule, Previous: &stale}, "", nil, 0, []string{"GET"}, 409, false},
		{"stale during write", policyEdit{Rule: &newRule, Previous: &previous}, "", nil, 2, []string{"GET", "PUT"}, 409, false},
		{"stale during verification", policyEdit{Rule: &newRule, Previous: &previous}, latest, nil, 3, []string{"GET", "PUT", "GET"}, 409, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newTestServer(t)
			verified, unverified := make(chan dockEvent, 3), make(chan dockEvent, 3)
			s.dockEventsMu.Lock()
			s.dockEventSubs[verified], s.dockEventSubs[unverified] = true, false
			s.dockEventsMu.Unlock()
			t.Cleanup(func() {
				s.dockEventsMu.Lock()
				delete(s.dockEventSubs, verified)
				delete(s.dockEventSubs, unverified)
				s.dockEventsMu.Unlock()
			})
			var calls []string
			current := true
			req := func(_ context.Context, method, path string, body io.Reader, contentType string) (int, []byte, error) {
				calls = append(calls, method)
				if path != rulePath {
					t.Fatalf("unexpected path %q", path)
				}
				if len(calls) == test.staleAt {
					current = false
				}
				if method == http.MethodPut {
					b, _ := io.ReadAll(body)
					if string(b) != "{\"rule\":\"new\\nrule\"}" || contentType != "application/json" {
						t.Fatalf("unexpected write: %s / %s", b, contentType)
					}
					return 200, []byte("{\"code\":200}"), test.writeErr
				}
				if len(calls) == 1 {
					return 200, []byte(old), nil
				}
				return 200, []byte(test.post), nil
			}
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPut, "/chzzkdock/chat-rules", strings.NewReader("{}"))
			s.policyWriteMu.Lock()
			s.serveChatPolicy(w, r, chatGuidelines, c, 0, test.edit, true, req, func() bool { return current })
			s.policyWriteMu.Unlock()
			if w.Code != test.wantCode || !reflect.DeepEqual(calls, test.wantCalls) {
				t.Fatalf("status, calls = %d/%v want %d/%v", w.Code, calls, test.wantCode, test.wantCalls)
			}
			if len(unverified) != 0 {
				t.Fatal("published state to an ineligible theme subscriber")
			}
			if !test.wantEvent {
				if len(verified) != 0 {
					t.Fatal("unexpected event for unverifiable/stale response")
				}
				return
			}
			if len(verified) != 1 {
				t.Fatalf("want one shared snapshot, got %d", len(verified))
			}
			event := <-verified
			var result, delivered policyUpdate
			if json.Unmarshal(w.Body.Bytes(), &result) != nil || json.Unmarshal([]byte(event.data), &delivered) != nil ||
				result.Revision != delivered.Revision || result.OK != (w.Code == 200) || result.OK != delivered.OK ||
				string(result.State) != string(delivered.State) || result.Channel != c {
				t.Fatalf("response and event diverged: %s / %s", w.Body.String(), event.data)
			}
			if result.OK && string(result.State) != "{\"rule\":\"new\\nrule\"}" {
				t.Fatalf("invalid canonical rule: %s", result.State)
			}
			if event.current == nil || !event.current() {
				t.Fatal("private event lost live account guard")
			}
			current = false
			if event.current() {
				t.Fatal("queued event still eligible after account switch")
			}
		})
	}
}

func TestChatPolicyWordReflection(t *testing.T) {
	v := wordValue{Word: "sample", Match: "EXACT"}
	list := policyContent{Words: []chatWord{{ID: 5, wordValue: v}}}
	edit := policyEdit{wordValue: v, IDs: []int64{5, 9}}
	if !edit.reflected(http.MethodPost, chatWords, 0, list) ||
		!edit.reflected(http.MethodPut, chatWords, 5, list) ||
		edit.reflected(http.MethodPut, chatWords, 9, list) ||
		edit.reflected(http.MethodDelete, chatWords, 0, list) ||
		edit.reflected(http.MethodDelete, chatWords, 5, list) ||
		!edit.reflected(http.MethodDelete, chatWords, 9, list) {
		t.Fatal("incorrect creation/edit/removal verification")
	}
}
