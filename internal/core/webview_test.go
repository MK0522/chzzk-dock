package core

import (
	"os"
	"strings"
	"testing"
)

func TestRedactURLForLog(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"https://chzzk.naver.com/live/1234/chat?auth=123", "https://chzzk.naver.com/live/1234/chat"},
		{"https://chzzk.naver.com/overlay/secret-key?auth=123", "https://chzzk.naver.com/overlay/[가림]"},
		{"http://127.0.0.1:8081/index.html?foo=bar", "http://127.0.0.1:8081/index.html"},
		{"about:blank", "<invalid-url>"},
		{"", "<invalid-url>"},
	}
	for _, tc := range cases {
		if got := redactURLForLog(tc.raw); got != tc.want {
			t.Errorf("redactURLForLog(%q) = %q; want %q", tc.raw, got, tc.want)
		}
	}
}

func TestIsTrustedWebMessageSource(t *testing.T) {
	cases := []struct {
		name     string
		source   string
		expected string
		want     bool
	}{
		{"exact dock match", "http://127.0.0.1:8081/index.html", "http://127.0.0.1:8081", true},
		{"localhost loopback parity", "http://localhost:8081/index.html", "http://127.0.0.1:8081", true},
		{"different loopback port rejected", "http://127.0.0.1:9999/evil", "http://127.0.0.1:8081", false},
		{"naver login redirect allowed", "https://nid.naver.com/nidlogin.login", "https://chzzk.naver.com/live/123/chat", true},
		{"untrusted external rejected", "https://evil.example/phish", "https://chzzk.naver.com/live/123/chat", false},
		{"http naver downgrade rejected", "http://nid.naver.com/login", "https://nid.naver.com/nidlogin.login", false},
		{"file scheme rejected", "file:///C:/test.html", "http://127.0.0.1:8081", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTrustedWebMessageSource(tc.source, tc.expected); got != tc.want {
				t.Fatalf("isTrustedWebMessageSource(%q, %q) = %v; want %v", tc.source, tc.expected, got, tc.want)
			}
		})
	}
}

func TestAllWebViewInstancesHardenDevTools(t *testing.T) {
	var userBuf strings.Builder
	for _, name := range []string{"webview_window.go", "webview_dock.go", "webview_tool.go"} {
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("failed to read %s: %v", name, err)
		}
		userBuf.Write(src)
	}
	authSrc, err := os.ReadFile("auth_webview.go")
	if err != nil {
		t.Fatalf("failed to read auth_webview.go: %v", err)
	}

	userText := userBuf.String()
	authText := string(authSrc)

	if !strings.Contains(userText, "PutAreDevToolsEnabled(false)") ||
		!strings.Contains(userText, "PutAreHostObjectsAllowed(false)") ||
		!strings.Contains(userText, "PutIsZoomControlEnabled(false)") ||
		!strings.Contains(userText, "PutIsPasswordAutosaveEnabled(false)") ||
		!strings.Contains(userText, "PutIsGeneralAutofillEnabled(false)") {
		t.Fatalf("hardenWebViewSettings must disable DevTools, HostObjects, ZoomControl, PasswordAutosave, and GeneralAutofill")
	}
	if strings.Count(userText, "hardenWebViewSettings(") < 3 {
		t.Fatalf("expected hardenWebViewSettings to be defined and called in both InitDockWindow and RunToolWebview")
	}
	if !strings.Contains(authText, "hardenWebViewSettings(chromium)") {
		t.Fatalf("expected RunLoginWebview in auth_webview.go to invoke hardenWebViewSettings")
	}
}

func TestIsChzzkChatURLRejectsDotDotTraversal(t *testing.T) {
	if !isChzzkChatURL("https://chzzk.naver.com/live/abc123/chat") {
		t.Fatal("expected valid chzzk chat URL to pass")
	}
	if isChzzkChatURL("https://chzzk.naver.com/live/../chat") {
		t.Fatal("expected dot-dot traversal URL to be rejected")
	}
	if isChzzkChatURL("https://chzzk.naver.com/live/abc123/chat/../../secret") {
		t.Fatal("expected normalized non-chat path to be rejected")
	}
}

func TestOverlayProfilesIsolatedFromWebviewProfile(t *testing.T) {
	linked := true
	cfgLinked := ToolWebviewConfig{ProfileDir: "webview_profile"}
	configureOverlayLogin(&cfgLinked, OverlayLayer{ID: "chzzk", LinkLogin: &linked})
	if strings.Contains(cfgLinked.ProfileDir, "webview_profile") || !strings.Contains(cfgLinked.ProfileDir, "overlay_profiles") {
		t.Fatalf("login-linked overlay must use isolated overlay_profiles dir, got %q", cfgLinked.ProfileDir)
	}
	if cfgLinked.CookieInjector == nil {
		t.Fatal("login-linked overlay must keep CookieInjector")
	}

	unlinked := false
	cfgAnon := ToolWebviewConfig{ProfileDir: "webview_profile"}
	configureOverlayLogin(&cfgAnon, OverlayLayer{ID: "chzzk", LinkLogin: &unlinked})
	if !strings.Contains(cfgAnon.ProfileDir, "overlay_profiles_anonymous") || cfgAnon.CookieInjector != nil {
		t.Fatalf("unlinked overlay must use overlay_profiles_anonymous without CookieInjector, got %q", cfgAnon.ProfileDir)
	}
}

func TestInterceptedWebLinkRouting(t *testing.T) {
	for _, tc := range []struct {
		tag, raw string
		external bool
		want     string
	}{
		{"external enabled", "https://example.com/path", true, "external"},
		{"external disabled", "https://example.com/path", false, "isolated"},
		{"explicit naver popup", "https://chzzk.naver.com/path", false, "isolated"},
		{"explicit local popup", "http://127.0.0.1:8081/", false, "isolated"},
		{"non-web protocol", "file:///tmp/secret", true, ""},
		{"relative URL", "//example.com", false, ""},
		{"credentials", "https://user:pass@example.com/", false, ""},
		{"control character", "https://example.com/\nnot-a-link", false, ""},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			got := ""
			err := routeWebLink(tc.raw, tc.external, func(v string) error {
				if v != tc.raw {
					t.Fatal(v)
				}
				got = "external"
				return nil
			}, func(v string) error {
				if v != tc.raw {
					t.Fatal(v)
				}
				got = "isolated"
				return nil
			})
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, err=%v; want %q", got, err, tc.want)
			}
		})
	}
}
func TestInterceptedWebLinkFreshPreference(t *testing.T) {
	for _, tc := range []struct {
		data           string
		fallback, want bool
	}{
		{`{"external_browser_guard":false}`, true, false},
		{`{"external_browser_guard":true}`, false, true},
		{`{}`, false, true},
		{`{"external_browser_guard":`, false, false},
	} {
		if got := externalBrowserForLink([]byte(tc.data), tc.fallback); got != tc.want {
			t.Fatalf("prefs %q -> %t, want %t", tc.data, got, tc.want)
		}
	}
}

func TestFitWindowToWorkArea(t *testing.T) {
	for _, tc := range []struct {
		work   RECT
		center bool
		want   [4]int
	}{
		{RECT{0, 0, 1366, 728}, true, [4]int{443, 0, 480, 728}},
		{RECT{-1280, 40, 0, 720}, false, [4]int{-480, 40, 480, 680}},
	} {
		x, y, w, h := fitWindowToWorkArea(0, -41, 480, 850, tc.work, tc.center)
		if got := [4]int{x, y, w, h}; got != tc.want {
			t.Fatalf("work area %+v: got %v, want %v", tc.work, got, tc.want)
		}
	}
}

func TestOfficialChatThemeScriptScope(t *testing.T) {
	const channel = "0123456789abcdef0123456789abcdef"
	const target = "https://chzzk.naver.com/live/" + channel + "/chat"
	for _, dark := range []bool{false, true} {
		script := officialChatThemeScript(target, dark)
		mode := `"light"`
		if dark {
			mode = `"dark"`
		}
		for _, want := range []string{`window.top!==window`, `location.origin!=="https://chzzk.naver.com"`, `location.pathname!=="/live/` + channel + `/chat"`, `const mode=` + mode, `localStorage.setItem("theme",mode)`, `new StorageEvent("storage"`} {
			if !strings.Contains(script, want) {
				t.Fatalf("missing guarded theme operation %q", want)
			}
		}
	}
	for _, invalid := range []string{
		"http://chzzk.naver.com/live/" + channel + "/chat",
		"https://example.invalid/live/" + channel + "/chat",
		"https://chzzk.naver.com/iframe/live/" + channel + "/chat",
		"https://chzzk.naver.com/live/" + channel + "/chat/else",
		"https://chzzk.naver.com/live/bad/chat",
		"https://user@chzzk.naver.com/live/" + channel + "/chat",
	} {
		if script := officialChatThemeScript(invalid, false); script != "" {
			t.Fatalf("unexpected external theme operation for %q", invalid)
		}
	}
}
