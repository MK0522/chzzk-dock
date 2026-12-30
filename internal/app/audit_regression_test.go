package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"chzzk-dock/internal/core"
)

func TestSessionCheckFailureIsNotExpiry(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusServiceUnavailable} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		s := newTestServer(t)
		s.naverGameAPIBaseURL = server.URL
		views := s.buildSessionViews(core.Config{Sessions: []core.SessionToken{{NidAut: "test", NidSes: "test"}}})
		server.Close()
		if views[0].Expired != (code == http.StatusUnauthorized) || views[0].Expired == views[0].CheckFailed {
			t.Fatalf("status %d: %+v", code, views[0])
		}
	}
}

func TestTryRefreshActiveSessionCooldownAndConcurrent(t *testing.T) {
	s := newTestServer(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	seedTestSessions(t, s, core.SessionToken{NidAut: "aut-a", NidSes: "old-ses"})

	// Waiters seeing the same failedSes after another caller rotated NID_SES return true without hitting Naver.
	s.sessionRefreshMu.Lock()
	var wg sync.WaitGroup
	results := make(chan bool, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- s.tryRefreshActiveSession(t.Context(), "test", "old-ses", false)
		}()
	}
	time.Sleep(30 * time.Millisecond)
	if !core.ReplaceSessionTokens("aut-a", "old-ses", "aut-a", "new-ses", true) {
		s.sessionRefreshMu.Unlock()
		t.Fatal("replace failed")
	}
	s.sessionRefreshMu.Unlock()
	wg.Wait()
	close(results)
	for ok := range results {
		if !ok {
			t.Fatal("concurrent waiter falsely returned false after another goroutine refreshed NID_SES")
		}
	}

	// Post-refresh revision matches cooldown so immediate repeat with new failedSes is skipped.
	s.SetCachedActiveChannelId("channel-a")
	_, rev := s.dockAccountSnapshot()
	s.lastSessionRefreshRev = rev
	s.lastSessionRefreshAut = "aut-a"
	s.lastSessionRefreshAttempt = time.Now()
	if s.tryRefreshActiveSession(t.Context(), "test", "new-ses", false) {
		t.Fatal("cooldown did not block immediate refresh attempt on same revision")
	}
}

func TestAdMonitorUncachedSessionAndFetchErrorBackoff(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := newTestServer(t, func(cfg *ServerConfig) {
		cfg.ChzzkAPIBaseURL = srv.URL
		cfg.NaverGameAPIBaseURL = srv.URL
	})
	seedTestSessions(t, s, core.SessionToken{NidAut: "aut-expired", NidSes: "ses-expired"})
	if err := core.SaveOverlayLayers([]core.OverlayLayer{{ID: "ad-hud", Name: "Ad HUD", Enabled: true}}); err != nil {
		t.Fatal(err)
	}

	// Uncached active channel must NOT poll getUserStatus on every 1s tick.
	s.adMonitor.tick(false)
	if hits.Load() != 0 {
		t.Fatalf("expected 0 upstream hits for uncached channel, got %d", hits.Load())
	}

	// Fetch failure inside executeAutoPostponeLoop must set a 60s retry backoff.
	s.SetCachedActiveChannelId("cid-live")
	rem := 120
	cnt := 2
	initial := &core.AdTimelineState{
		ChannelID:             "cid-live",
		IsLive:                true,
		RemainedSecond:        &rem,
		RemainedPostponeCount: &cnt,
		State:                 "WARN_10M",
	}
	s.adMonitor.executeAutoPostponeLoop("cid-live", core.OverlayLayer{ID: "ad-hud", Enabled: true}, initial)
	s.adMonitor.mu.Lock()
	retryAfter := s.adMonitor.autoPostponeRetryAfter
	s.adMonitor.mu.Unlock()
	if time.Until(retryAfter) < 30*time.Second {
		t.Fatalf("expected autoPostponeRetryAfter backoff after fetch failure, got %v", retryAfter)
	}
}

func TestMissionDonationNullBodyReturns400(t *testing.T) {
	s := newTestServer(t)
	setupIsolatedConfig(t, s, "channel-1234567890")
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/chzzkdock/donations/details/mission", strings.NewReader("null"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-ChzzkDock-Channel", "channel-1234567890")
	s.handleChzzkDonationDetailMissionPut(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on null JSON body, got %d", w.Code)
	}
}

func TestObsReadGateRecoversFromPanic(t *testing.T) {
	var gate obsReadGate[string]
	func() {
		defer func() { _ = recover() }()
		_, _ = gate.read(t.Context(), "k", func() string { panic("boom") })
	}()
	val, ok := gate.read(t.Context(), "k", func() string { return "recovered" })
	if !ok || val != "recovered" {
		t.Fatalf("obsReadGate wedged after panic: val=%q ok=%v", val, ok)
	}
}
