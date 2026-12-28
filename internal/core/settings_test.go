package core

import (
	"os"
	"path/filepath"
	"testing"

	"chzzk-dock/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }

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
