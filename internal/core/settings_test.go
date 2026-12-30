package core

import (
	"os"
	"path/filepath"
	"testing"

	"chzzk-dock/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }

func TestUnreadableSettingsPreserveOriginal(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	p := SettingsFilePath()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := LoadSettingsWithError(); err == nil {
			t.Fatal("missing read error")
		}
	}
	if err := SaveSettings(defaultAppSettings()); err == nil {
		t.Fatal("overwrote invalid settings")
	}
	if raw, err := os.ReadFile(p); err != nil || string(raw) != "{" {
		t.Fatalf("original changed: %q %v", raw, err)
	}
}

func TestConcurrentBroadcastPresets(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	base, err := GetBroadcastPresets()
	if err != nil || len(base) != 0 {
		t.Fatalf("load: %v %v", base, err)
	}
	a := []BroadcastPreset{{ID: "a", Name: "A", Title: "A"}}
	b := []BroadcastPreset{{ID: "b", Name: "B", Title: "B"}}
	if _, err := SaveBroadcastPresets(base, a); err != nil {
		t.Fatal(err)
	}
	saved, err := SaveBroadcastPresets(base, b)
	if err != nil || len(saved) != 2 || saved[0].ID != "a" || saved[1].ID != "b" {
		t.Fatalf("merge: %v %v", saved, err)
	}
	if _, err := SaveBroadcastPresets(a, []BroadcastPreset{}); err != ErrPresetsChanged {
		t.Fatalf("stale delete: %v", err)
	}
	if _, err := SaveBroadcastPresets(nil, b); err != ErrPresetsChanged {
		t.Fatalf("missing base: %v", err)
	}
}

func TestViewerCountPreferenceOnDisk(t *testing.T) {
	oldLoaded, oldSettings := settingsLoaded, cachedSettings
	t.Cleanup(func() { settingsLoaded, cachedSettings = oldLoaded, oldSettings })
	for _, tc := range []struct {
		name, json string
		want       bool
	}{
		{"fresh", "", false}, {"missing", "{}", false},
		{"enabled", `{"show_viewer_count":true}`, true},
		{"disabled", `{"show_viewer_count":false}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LOCALAPPDATA", t.TempDir())
			if tc.json != "" {
				p := SettingsFilePath()
				if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(tc.json), 0600); err != nil {
					t.Fatal(err)
				}
			}
			settingsLoaded = false
			s := LoadSettings()
			if got := s.IsShowViewerCount(); got != tc.want {
				t.Fatalf("load: got %v, want %v", got, tc.want)
			}
			if err := SaveSettings(s); err != nil {
				t.Fatal(err)
			}
			settingsLoaded = false
			if got := LoadSettings().IsShowViewerCount(); got != tc.want {
				t.Fatalf("reload: got %v, want %v", got, tc.want)
			}
		})
	}
}
