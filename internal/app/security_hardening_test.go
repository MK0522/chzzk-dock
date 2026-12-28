package app

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"chzzk-dock/internal/core"
)

func addTestDockAuth(r *http.Request) {
	r.Header.Set("X-Requested-With", "ChzzkDock")
	r.AddCookie(&http.Cookie{
		Name:  core.DockSessionCookieName,
		Value: core.GetDockSessionToken(),
	})
}

func TestHTMLPagesIssueSessionCookie(t *testing.T) {
	router := newTestServer(t).Handler()
	paths := []string{
		"/",
		"/index.html",
		"/mini",
		"/stats",
		"/stat",
		"/ui/ad-hud/index.html",
		"/ui/collab-chat/index.html",
		"/ui/diagnostic-log/index.html",
	}
	for _, p := range paths {
		t.Run(p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081"+p, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d want 200", w.Code)
			}
			var found *http.Cookie
			for _, c := range w.Result().Cookies() {
				if c.Name == core.DockSessionCookieName {
					found = c
					break
				}
			}
			if found == nil {
				t.Fatalf("missing %s cookie on %s", core.DockSessionCookieName, p)
			}
			if !found.HttpOnly || found.SameSite != http.SameSiteStrictMode || found.Path != "/" || found.Value != core.GetDockSessionToken() {
				t.Fatalf("unexpected cookie attributes: %+v", found)
			}
		})
	}
}

func TestSessionTokenAndOriginEnforcement(t *testing.T) {
	router := newTestServer(t).Handler()
	tok := core.GetDockSessionToken()

	t.Run("browser API rejects missing or wrong token and bad origin/fetch-site", func(t *testing.T) {
		cases := []struct {
			name      string
			cookie    string
			origin    string
			fetchSite string
			want      int
		}{
			{"missing cookie", "", "", "", http.StatusForbidden},
			{"wrong cookie", strings.Repeat("f", 64), "", "", http.StatusForbidden},
			{"cross-origin host", tok, "http://evil.example:8081", "", http.StatusForbidden},
			{"wrong port origin", tok, "http://127.0.0.1:9999", "", http.StatusForbidden},
			{"cross-site fetch metadata", tok, "", "cross-site", http.StatusForbidden},
			{"valid cookie and same-origin", tok, "http://127.0.0.1:8081", "same-origin", http.StatusOK},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081/update-status", nil)
				req.Header.Set("X-Requested-With", "ChzzkDock")
				if tc.cookie != "" {
					req.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: tc.cookie})
				}
				if tc.origin != "" {
					req.Header.Set("Origin", tc.origin)
				}
				if tc.fetchSite != "" {
					req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
				}
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				if w.Code != tc.want {
					t.Fatalf("status=%d want %d body=%s", w.Code, tc.want, w.Body.String())
				}
			})
		}
	})

	t.Run("SSE /events/theme enforces cookie and origin", func(t *testing.T) {
		cases := []struct {
			name      string
			cookie    string
			origin    string
			fetchSite string
			want      int
		}{
			{"missing cookie", "", "", "", http.StatusForbidden},
			{"wrong cookie", strings.Repeat("0", 64), "", "", http.StatusForbidden},
			{"bad origin", tok, "http://127.0.0.1:9999", "", http.StatusForbidden},
			{"cross-site", tok, "", "cross-site", http.StatusForbidden},
			{"valid cookie", tok, "http://127.0.0.1:8081", "same-origin", http.StatusOK},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081/events/theme", nil).WithContext(ctx)
				if tc.cookie != "" {
					req.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: tc.cookie})
				}
				if tc.origin != "" {
					req.Header.Set("Origin", tc.origin)
				}
				if tc.fetchSite != "" {
					req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
				}
				w := httptest.NewRecorder()
				done := make(chan struct{})
				go func() {
					defer close(done)
					router.ServeHTTP(w, req)
				}()
				// Wait briefly for handler to write headers, then cancel SSE stream.
				time.Sleep(30 * time.Millisecond)
				cancel()
				<-done
				if w.Code != tc.want {
					t.Fatalf("status=%d want %d", w.Code, tc.want)
				}
			})
		}
	})
}

func TestOBSThumbnailWriteExemptButReserveRequiresCookie(t *testing.T) {
	s := newTestServer(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	s.SetPort(p)

	id := strings.Repeat("b", 32)
	// reserve without cookie -> 403
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/obs-plugin/thumbnail/reserve", nil)
	req.Header.Set("X-Requested-With", "ChzzkDock")
	req.Header.Set("Origin", srv.URL)
	req.Header.Set(obsThumbnailJob, id)
	req.Header.Set(obsThumbnailUser, "chan")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("reserve without cookie got %d, want 403", res.StatusCode)
	}

	// write without cookie reaches writer ticket validation (404 for unknown ticket, not 403 from cookie middleware).
	jpg := testObsThumbnailJPEG(t, 4, 5)
	req2, _ := http.NewRequest(http.MethodPost, srv.URL+"/obs-plugin/thumbnail/write", bytes.NewReader(jpg))
	req2.Header.Set("X-Requested-With", "ChzzkDock")
	req2.Header.Set("Content-Type", "image/jpeg")
	req2.Header.Set(obsThumbnailJob, id)
	req2.Header.Set(obsThumbnailKey, strings.Repeat("c", 32))
	res2, err := srv.Client().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if res2.StatusCode != http.StatusNotFound {
		t.Fatalf("write without cookie got %d, want 404 (ticket check, not cookie 403)", res2.StatusCode)
	}
}

func TestCollabPublicViewNativeCapOrCookie(t *testing.T) {
	s := newTestServer(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	s.SetPort(p)

	cap, err := s.collabViewerNonce()
	if err != nil {
		t.Fatal(err)
	}

	// Neither cookie nor cap -> 403
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/collab-chat/public-view", nil)
	req.Header.Set("X-Requested-With", "ChzzkDock")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("no auth got %d, want 403", res.StatusCode)
	}

	// Native cap without cookie -> 200
	req2, _ := http.NewRequest(http.MethodGet, srv.URL+"/collab-chat/public-view", nil)
	req2.Header.Set("X-Requested-With", "ChzzkDock")
	req2.Header.Set(core.CollabViewerTokenHeader, cap)
	res2, err := srv.Client().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("native cap got %d, want 200", res2.StatusCode)
	}

	// Browser cookie without cap -> 200
	req3, _ := http.NewRequest(http.MethodGet, srv.URL+"/collab-chat/public-view", nil)
	addTestDockAuth(req3)
	res3, err := srv.Client().Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	res3.Body.Close()
	if res3.StatusCode != http.StatusOK {
		t.Fatalf("cookie auth got %d, want 200", res3.StatusCode)
	}
}

func TestRequestBodySizeLimits(t *testing.T) {
	t.Run("bindJSON rejects >1MiB with 413", func(t *testing.T) {
		big := `{"data":"` + strings.Repeat("x", (1<<20)+16) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(big))
		w := httptest.NewRecorder()
		var dst map[string]any
		if bindJSON(w, req, &dst) {
			t.Fatal("expected bindJSON to reject >1MiB")
		}
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status=%d want 413", w.Code)
		}
	})

	t.Run("bindJSONLimit allows >1MiB when limit is 2MiB", func(t *testing.T) {
		mid := `{"data":"` + strings.Repeat("x", (1<<20)+16) + `"}`
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(mid))
		w := httptest.NewRecorder()
		var dst map[string]any
		if !bindJSONLimit(w, req, 2<<20, &dst) {
			t.Fatalf("expected bindJSONLimit(2MiB) to accept payload, got %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("serveChzzkBroadcastPut rejects >1MiB with 413", func(t *testing.T) {
		s := newTestServer(t)
		big := `{"defaultLiveTitle":"` + strings.Repeat("x", (1<<20)+16) + `"}`
		req := httptest.NewRequest(http.MethodPut, "/chzzkdock/broadcast", strings.NewReader(big))
		w := httptest.NewRecorder()
		sess := broadcastChannelSession{
			channel: "chan_test",
			current: func() bool { return true },
		}
		s.serveChzzkBroadcastPut(w, req, sess)
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status=%d want 413 body=%s", w.Code, w.Body.String())
		}
	})
}

func TestSecurityHeadersCSPAndNewAssets(t *testing.T) {
	router := newTestServer(t).Handler()

	htmlPaths := []string{
		"/",
		"/mini",
		"/stats",
		"/ui/ad-hud/index.html",
		"/ui/collab-chat/index.html",
		"/ui/diagnostic-log/index.html",
	}
	for _, p := range htmlPaths {
		t.Run("csp:"+p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081"+p, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("status=%d want 200", w.Code)
			}
			if w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("missing nosniff on %s", p)
			}
			csp := w.Header().Get("Content-Security-Policy")
			if !strings.Contains(csp, "script-src 'self';") || strings.Contains(csp, "'unsafe-eval'") {
				t.Fatalf("unexpected CSP on %s: %q", p, csp)
			}
		})
	}

	t.Run("nosniff on 404 and API", func(t *testing.T) {
		for _, p := range []string{"/does-not-exist", "/update-status"} {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081"+p, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("missing nosniff on %s (status %d)", p, w.Code)
			}
		}
	})

	t.Run("collab renderer keeps stricter CSP", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081"+core.CollabRendererPath, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d want 200", w.Code)
		}
		if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
			t.Fatalf("expected stricter default-src 'none' CSP, got %q", csp)
		}
	})

	t.Run("new external JS assets served", func(t *testing.T) {
		for _, p := range []string{
			"/ui/shared/theme-init.js",
			"/ui/ad-hud/app.js",
			"/ui/mini-dock/app.js",
			"/ui/stats-dock/js/metrics.js",
			"/ui/stats-dock/js/diagnosis.js",
			"/ui/stats-dock/js/storage.js",
			"/ui/stats-dock/js/obs-socket.js",
			"/ui/stats-dock/js/main.js",
			"/ui/main-dock/js/events.js",
		} {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8081"+p, nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
				t.Fatalf("asset %s failed: status=%d type=%q", p, w.Code, w.Header().Get("Content-Type"))
			}
		}
	})
}
