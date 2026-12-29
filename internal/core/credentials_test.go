package core

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestCredentialsConcurrentReadModifyWrite(t *testing.T) {
	UseInMemorySessions()
	t.Setenv("CHZZK_CRED_TARGET", "ChzzkObsDock/TestConcurrent")
	t.Cleanup(func() {
		CredDelete(GetTargetName())
		InvalidateConfigCache()
	})

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(id int) {
			defer wg.Done()
			_, ok := SaveConfig(map[string]any{
				"nid_aut": fmt.Sprintf("aut-%02d", id),
				"nid_ses": fmt.Sprintf("ses-%02d", id),
			})
			if !ok {
				t.Errorf("SaveConfig failed for worker %d", id)
			}
		}(i)
	}
	wg.Wait()

	cfg := LoadConfig()
	if len(cfg.Sessions) != workers {
		t.Fatalf("expected %d distinct sessions without lost updates, got %d", workers, len(cfg.Sessions))
	}

	// Mutate returned slice and confirm LoadConfig returns independent copies.
	origFirst := cfg.Sessions[0]
	cfg.Sessions[0] = SessionToken{NidAut: "mutated", NidSes: "mutated"}
	fresh := LoadConfig()
	if fresh.Sessions[0] != origFirst {
		t.Fatalf("LoadConfig leaked shared slice: got %+v, want %+v", fresh.Sessions[0], origFirst)
	}

	// Concurrent mix of reads, switches, replacements, and saves under -race.
	wg.Add(workers)
	for i := range workers {
		go func(id int) {
			defer wg.Done()
			for step := range 20 {
				c := LoadConfig()
				if len(c.Sessions) > 0 {
					c.Sessions[0].NidAut = "caller-mutated"
				}
				switch step % 4 {
				case 0:
					SwitchSession(id%max(1, len(c.Sessions)), nil)
				case 1:
					ReplaceSessionTokens(fmt.Sprintf("aut-%02d", id), "", fmt.Sprintf("aut-%02d", id), fmt.Sprintf("ses-%02d-%d", id, step), false)
				case 2:
					SaveConfig(map[string]any{
						"nid_aut": fmt.Sprintf("aut-%02d", id),
						"nid_ses": fmt.Sprintf("ses-%02d-%d", id, step),
					})
				case 3:
					_ = LoadConfig()
				}
			}
		}(i)
	}
	wg.Wait()

	// Remove all sessions safely.
	for range 200 {
		if len(LoadConfig().Sessions) == 0 {
			break
		}
		RemoveSession(0)
	}
	if got := len(LoadConfig().Sessions); got != 0 {
		t.Fatalf("expected 0 sessions after removal, got %d", got)
	}
}

func TestCookieCapturingTransportAndGuards(t *testing.T) {
	base := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		if req.URL.Hostname() == "nid.naver.com" {
			rec.Header().Add("Set-Cookie", "NID_SES=naver_ses; Path=/; Secure")
		} else {
			rec.Header().Add("Set-Cookie", "NID_SES=evil_ses; Path=/; Secure")
		}
		return rec.Result(), nil
	})
	tr := &cookieCapturingTransport{transport: base, captured: make(map[string]string)}
	for _, raw := range []string{"https://nid.naver.com/step1", "https://example.invalid/step2", "http://nid.naver.com/insecure"} {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatalf("RoundTrip(%s): %v", raw, err)
		}
		_ = resp.Body.Close()
	}
	if tr.captured["NID_SES"] != "naver_ses" {
		t.Fatalf("expected only HTTPS Naver cookie capture, got %q", tr.captured["NID_SES"])
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestFetchNaverUserStatus(t *testing.T) {
	var body string
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name     string
		code     int
		body     string
		wantOK   bool
		wantErr  bool
		wantUser string
	}{
		{"logged in", 200, `{"content":{"loggedIn":true,"userIdHash":"cid-1","nickname":"nick"}}`, true, false, "cid-1"},
		{"logged out", 200, `{"content":{"loggedIn":false}}`, false, false, ""},
		{"unauthorized", 401, ``, false, false, ""},
		{"server error", 500, ``, false, false, ""},
		{"malformed", 200, `{bad json`, false, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body = tc.code, tc.body
			st, err := FetchNaverUserStatus(t.Context(), srv.URL, "a", "s")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v wantErr=%v", err, tc.wantErr)
			}
			if st.StatusCode != tc.code || st.LoggedIn != tc.wantOK || st.UserIdHash != tc.wantUser {
				t.Fatalf("unexpected status: %+v", st)
			}
		})
	}
}

func TestSessionMutationExactGuards(t *testing.T) {
	UseInMemorySessions()
	t.Setenv("CHZZK_CRED_TARGET", "ChzzkObsDock/TestExactGuards")
	t.Cleanup(func() {
		CredDelete(GetTargetName())
		InvalidateConfigCache()
	})
	SaveConfig(map[string]any{"nid_aut": "aut1", "nid_ses": "ses1"})
	SaveConfig(map[string]any{"nid_aut": "aut2", "nid_ses": "ses2"})

	if ReplaceSessionTokens("aut2", "wrong-ses", "aut2", "ses-new", true) {
		t.Fatal("exact replace accepted mismatched NID_SES")
	}
	if !ReplaceSessionTokens("aut2", "ses2", "aut2", "ses-new", true) {
		t.Fatal("exact replace rejected active matching session")
	}
	if SwitchSession(1, &[2]SessionToken{{NidAut: "aut2", NidSes: "stale"}, {NidAut: "aut1", NidSes: "ses1"}}) {
		t.Fatal("SwitchSession accepted stale expected snapshot")
	}
	if !SwitchSession(1, &[2]SessionToken{{NidAut: "aut2", NidSes: "ses-new"}, {NidAut: "aut1", NidSes: "ses1"}}) {
		t.Fatal("SwitchSession rejected matching expected snapshot")
	}
	if got := LoadConfig(); got.NidAut != "aut1" || got.NidSes != "ses1" {
		t.Fatalf("unexpected active session after switch: %+v", got)
	}
}
