package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCompareSemVer(t *testing.T) {
	tests := []struct {
		v1       string
		v2       string
		expected int // -1 (v1 < v2), 0 (v1 == v2), 1 (v1 > v2)
		desc     string
	}{
		// 1. 메이저/마이너/패치 기본 비교
		{"v0.6.3", "v0.6.4", -1, "패치 버전 증가"},
		{"v0.6.4", "v0.6.3", 1, "패치 버전 감소"},
		{"v0.6.3", "v0.7.0", -1, "마이너 버전 증가"},
		{"v1.0.0", "v0.9.9", 1, "메이저 버전 증가"},
		{"v0.6.3", "v0.6.3", 0, "동일 정식 버전"},
		{"0.6.3", "v0.6.3", 0, "접두사 v 유무 동일"},

		// 2. 정식 버전 vs 사전 릴리즈 (SemVer 2.0: 정식 버전 > 사전 릴리즈)
		{"v0.6.3-alpha1", "v0.6.3", -1, "사전 릴리즈 < 정식 버전"},
		{"v0.6.3", "v0.6.3-beta1", 1, "정식 버전 > 사전 릴리즈"},
		{"v0.6.3-rc2", "v0.6.3", -1, "RC 버전 < 정식 버전"},

		// 3. 사전 릴리즈 단계 비교 (alpha < beta < rc)
		{"v0.6.3-alpha1", "v0.6.3-beta1", -1, "alpha < beta (사용자 케이스)"},
		{"v0.6.3-beta1", "v0.6.3-alpha1", 1, "beta > alpha"},
		{"v0.6.3-beta2", "v0.6.3-rc1", -1, "beta < rc"},

		// 4. 사전 릴리즈 내부 번호 비교 (숫자 크기 비교)
		{"v0.6.3-beta1", "v0.6.3-beta2", -1, "beta1 < beta2"},
		{"v0.6.3-beta2", "v0.6.3-beta10", -1, "beta2 < beta10 (숫자 정렬)"},
		{"v0.6.3-beta10", "v0.6.3-beta2", 1, "beta10 > beta2"},
		{"v0.6.3-alpha1", "v0.6.3-alpha1", 0, "동일 사전 릴리즈"},
		{"v0.6.2-Beta2", "v0.6.3-alpha1", -1, "이전 패치의 Beta < 다음 패치의 Alpha"},
	}

	for _, tc := range tests {
		actual := CompareSemVer(tc.v1, tc.v2)
		if actual != tc.expected {
			t.Errorf("[%s] CompareSemVer(%q, %q) = %d; want %d", tc.desc, tc.v1, tc.v2, actual, tc.expected)
		}
	}
}

func TestValidateExternalHTTPURL(t *testing.T) {
	validCases := []string{
		"https://chzzk.naver.com/live/123",
		"http://localhost:8081/stats",
		"  https://github.com/org/repo  ",
	}
	for _, raw := range validCases {
		got, ok := ValidateExternalHTTPURL(raw)
		if !ok || got == "" {
			t.Fatalf("expected valid external URL for %q, got ok=%v", raw, ok)
		}
	}

	invalidCases := []string{
		"",
		"file:///C:/Windows/System32/calc.exe",
		`\\127.0.0.1\c$\secret`,
		`C:\Windows\System32\cmd.exe`,
		"javascript:alert(1)",
		"ms-settings:privacy",
		"https://user:pass@chzzk.naver.com/",
		"https://chzzk.naver.com/\r\ncalc.exe",
		"https://chzzk.naver.com/\x00test",
	}
	for _, raw := range invalidCases {
		if got, ok := ValidateExternalHTTPURL(raw); ok {
			t.Fatalf("expected invalid external URL %q to be rejected, got %q", raw, got)
		}
	}
}

func TestAppDataDirAndWindowStateRoundtrip(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmp)

	wantDir := filepath.Join(tmp, "ChzzkObsDock")
	if got := appDataDir(); got != wantDir {
		t.Fatalf("appDataDir() = %q, want %q", got, wantDir)
	}
	if got := GetLogDir(); got != filepath.Join(wantDir, "logs") {
		t.Fatalf("GetLogDir() = %q", got)
	}

	saveDockWindowState(DockWindowState{X: 120, Y: 80, Width: 480, Height: 850, Topmost: true})
	loaded := loadDockWindowState()
	if loaded.X != 120 || loaded.Y != 80 || loaded.Width != 480 || loaded.Height != 850 || !loaded.Topmost {
		t.Fatalf("unexpected loadDockWindowState roundtrip: %+v", loaded)
	}

	// Dimensions below min (360x480) fall back to defaults (480x850)
	saveToolWindowState("dock_window.json", ToolWindowState{X: 10, Y: 20, Width: 200, Height: 200})
	fallback := loadDockWindowState()
	if fallback.Width != 480 || fallback.Height != 850 {
		t.Fatalf("expected small dock dimensions to fall back to 480x850, got %+v", fallback)
	}
}

func TestDockStartupAndShutdownDefaultsOnlyForNewSettings(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       bool
	}{
		{name: "new settings", want: true},
		{name: "explicitly disabled", data: `{"popup_on_start":false}`, want: false},
		{name: "explicitly enabled", data: `{"popup_on_start":true}`, want: true},
		{name: "legacy file", data: `{}`, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if tc.data != "" {
				if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := readAppSettings(path)
			if err != nil || got.IsPopupOnStart() != tc.want {
				t.Fatalf("IsPopupOnStart() = %v, want %v; err=%v", got.IsPopupOnStart(), tc.want, err)
			}
		})
	}
}

func TestOBSShutdownImmediateDefaultKeepsExistingChoice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	got, err := readAppSettings(path)
	if err != nil || got.WatchdogTimeoutSec != 0 || got.WatchdogDisabled {
		t.Fatalf("new settings did not choose immediate shutdown: %+v, %v", got, err)
	}
	for _, tc := range []struct {
		data    string
		seconds int
	}{
		{data: `{"watchdog_timeout_sec":60}`, seconds: 60},
		{data: `{"watchdog_disabled":true,"watchdog_timeout_sec":-1}`, seconds: -1},
	} {
		if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := readAppSettings(path)
		if err != nil || got.WatchdogTimeoutSec != tc.seconds {
			t.Fatalf("saved shutdown delay was not preserved: got %d, want %d, err=%v", got.WatchdogTimeoutSec, tc.seconds, err)
		}
	}
}
