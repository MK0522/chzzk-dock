package app

import (
	"chzzk-dock/internal/core"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCollabPartyPublishesBeforeProfile(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	profileEntered, releaseProfile, published, done := make(chan struct{}), make(chan struct{}), make(chan string, 1), make(chan struct{})
	go func() {
		defer close(done)
		loadPublicCollabParts(ctx, "owner", func(ctx context.Context, _ string) *core.CollabChannel {
			close(profileEntered)
			select {
			case <-releaseProfile:
			case <-ctx.Done():
			}
			return nil
		}, func(ctx context.Context, _ string) (collabPartySnapshot, bool) {
			select {
			case <-profileEntered:
				return collabPartySnapshot{members: []core.CollabChannel{{ID: "guest"}}}, true
			case <-ctx.Done():
				return collabPartySnapshot{}, false
			}
		}, func(party collabPartySnapshot) { published <- party.members[0].ID })
	}()
	select {
	case got := <-published:
		if got != "guest" {
			t.Fatal(got)
		}
	case <-ctx.Done():
		t.Fatal("party publication waited for the unfinished profile")
	}
	close(releaseProfile)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("worker did not finish")
	}
}

func TestCollabPartyMembershipNoticesAndScope(t *testing.T) {
	s := newTestServer(t)
	owner := strings.Repeat("a", 32)
	s.activeChannelIDLock.Lock()
	s.cachedActiveChannelID, s.cachedAccountRevision = owner, 701
	s.collabPartyCache.Lock()
	s.collabPartyCache.id, s.collabPartyCache.rev, s.collabPartyCache.good = owner, 701, core.CollabRoster{}
	s.collabPartyCache.Unlock()
	s.activeChannelIDLock.Unlock()
	baseline := s.currentCollabRosterNotice()
	s.publishCollabParty(owner, 700, collabPartySnapshot{members: []core.CollabChannel{{ID: "stale"}}})
	s.publishCollabParty(owner, 701, collabPartySnapshot{members: nil}) // no new channels
	if s.currentCollabRosterNotice() != baseline {
		t.Fatal("stale generation or unchanged empty result notified")
	}
	party := []core.CollabChannel{{ID: "a"}, {ID: "b"}}
	s.publishCollabParty(owner, 701, collabPartySnapshot{members: party})
	s.publishCollabParty(owner, 701, collabPartySnapshot{members: []core.CollabChannel{{ID: "b"}, {ID: "a", Name: "changed label"}}})
	if s.currentCollabRosterNotice() != baseline+1 {
		t.Fatal("a changed membership should notify once; order/name alone should not")
	}
	s.publishCollabParty(owner, 701, collabPartySnapshot{members: []core.CollabChannel{{ID: "b"}}})
	if s.currentCollabRosterNotice() != baseline+2 {
		t.Fatal("removal did not notify")
	}
}

func TestNativeCollabRosterNoticeBoundary(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s := newTestServer(t)
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	portNum, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	s.SetPort(portNum)
	cap, err := s.collabViewerNonce()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, nonce, origin string
		want                int
	}{
		{"missing capability", "", "", http.StatusForbidden},
		{"browser", cap, srv.URL, http.StatusForbidden},
		{"native", cap, "", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+core.CollabRosterNoticePath, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Requested-With", "ChzzkDock")
			req.Header.Set(core.CollabViewerTokenHeader, tc.nonce)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			res, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != tc.want {
				t.Fatalf("status %d, want %d", res.StatusCode, tc.want)
			}
			if tc.want == http.StatusOK {
				before := s.currentCollabRosterNotice()
				s.collabRosterNotices.publish()
				dec := json.NewDecoder(res.Body)
				for {
					var rev uint64
					if err := dec.Decode(&rev); err != nil {
						t.Fatal(err)
					}
					if rev > before {
						break
					}
				}
			}
		})
	}
}

func TestCollabViewerNativeViewerAccessBoundary(t *testing.T) {
	s := newTestServer(t, func(cfg *ServerConfig) { cfg.Port = 19861 })
	cap, err := s.collabViewerNonce()
	if err != nil || cap == "" {
		t.Fatal("no native capability")
	}
	host := fmt.Sprintf("127.0.0.1:%d", s.Port())
	owner := strings.Repeat("a", 32)
	wrapped := s.Handler()
	for _, tc := range []struct {
		name, host, remote, origin, fetch, cap string
		want                                   int
	}{
		{"without capability", host, "127.0.0.1:1431", "", "", "", 403},
		{"foreign host", "other.invalid:19861", "127.0.0.1:1431", "", "", cap, 403},
		{"foreign port", "127.0.0.1:19862", "127.0.0.1:1431", "", "", cap, 403},
		{"foreign peer", host, "192.0.2.21:453", "", "", cap, 403},
		{"browser origin", host, "127.0.0.1:1431", "http://" + host, "", cap, 403},
		{"browser metadata", host, "127.0.0.1:1431", "", "same-origin", cap, 403},
		{"native but stale", host, "127.0.0.1:1431", "", "", cap, 409},
	} {
		for _, route := range []struct{ method, path string }{
			{http.MethodGet, core.CollabViewerStreamPath},
			{http.MethodPost, core.CollabViewerSelectionPath},
		} {
			t.Run(route.method+"/"+tc.name, func(t *testing.T) {
				req := httptest.NewRequest(route.method, "http://"+host+route.path+"?owner="+owner+"&generation=999999999999&channel="+owner, nil)
				req.Host = tc.host
				req.RemoteAddr = tc.remote
				req.Header.Set(core.CollabViewerTokenHeader, tc.cap)
				req.Header.Set("X-Requested-With", "ChzzkDock")
				if tc.origin != "" {
					req.Header.Set("Origin", tc.origin)
				}
				if tc.fetch != "" {
					req.Header.Set("Sec-Fetch-Site", tc.fetch)
				}
				w := httptest.NewRecorder()
				wrapped.ServeHTTP(w, req)
				if w.Code != tc.want {
					t.Fatalf("want %d got %d", tc.want, w.Code)
				}
			})
		}
	}
}

func TestCollabAppearancePreservesSavedRoster(t *testing.T) {
	saved := core.DefaultCollabSettings()
	saved.Manual = []core.CollabChannel{{ID: strings.Repeat("a", 32)}}
	saved.Exclusion = &core.CollabExclusion{Party: "P", IDs: []string{strings.Repeat("b", 32)}}
	draft := core.DefaultCollabSettings()
	draft.Auto = false
	draft.Manual = []core.CollabChannel{{ID: strings.Repeat("c", 32)}}
	draft.Scale = 140
	draft.Layout = "C"
	got := collabAppearance(&saved, &draft)
	if !got.Auto || got.Manual[0] != saved.Manual[0] || got.Exclusion != saved.Exclusion || got.Scale != 140 || got.Layout != "C" || saved.Scale != 100 || draft.Auto {
		t.Fatal(got)
	}
}
