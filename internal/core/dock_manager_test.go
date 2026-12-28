package core

import (
	"os"
	"path/filepath"
	"testing"
)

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
	if got := AppDataDir(); got != wantDir {
		t.Fatalf("AppDataDir() = %q, want %q", got, wantDir)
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
