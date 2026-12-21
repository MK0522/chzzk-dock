package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortableDataRootAndSettings(t *testing.T) {
	installRoot := t.TempDir()
	t.Setenv("LOCALAPPDATA", installRoot)
	exe := filepath.Join(t.TempDir(), "renamed.exe")
	dir, err := preparePortableData(exe)
	if want := filepath.Join(filepath.Dir(exe), "Data"); err != nil || !strings.EqualFold(dir, want) {
		t.Fatalf("data=%q, want %q, err=%v", dir, want, err)
	}
	oldEdition, oldDir := distribution, portableDataDir
	t.Cleanup(func() { distribution, portableDataDir = oldEdition, oldDir })
	distribution, portableDataDir = "portable", dir
	if getSettingsFilePath() != filepath.Join(dir, "settings.json") {
		t.Fatalf("wrong portable settings path: %s", getSettingsFilePath())
	}
	if _, err := UpdateSettings(func(settings *AppSettings) error {
		settings.HttpPort = 8123
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if settings, err := readAppSettings(filepath.Join(dir, "settings.json")); err != nil || settings.HttpPort != 8123 {
		t.Fatalf("portable settings did not round-trip: port=%d err=%v", settings.HttpPort, err)
	}
	if info, err := CheckForUpdate("1.0.0", true); err != nil || !info.ManualOnly || info.HasUpdate || info.LatestVersion != "" {
		t.Fatalf("manual check reported release information: %+v, %v", info, err)
	}
	if err := ExecuteUpdate(UpdateInfo{}, nil); err == nil {
		t.Fatal("portable launched the installed-edition updater")
	}
	t.Setenv("CHZZK_CRED_TARGET", "")
	if GetTargetName() == CRED_TARGET_NAME {
		t.Fatal("portable must not use installed credentials")
	}
	if _, err := os.Stat(filepath.Join(installRoot, "ChzzkObsDock")); !os.IsNotExist(err) {
		t.Fatalf("installed data was touched: %v", err)
	}
	distribution = "installed"
	if getSettingsFilePath() != filepath.Join(installRoot, "ChzzkObsDock", "settings.json") {
		t.Fatalf("wrong installed settings path: %s", getSettingsFilePath())
	}
}

func TestPortableDataCannotFallback(t *testing.T) {
	parent := t.TempDir()
	if err := os.WriteFile(filepath.Join(parent, "Data"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	if dir, err := preparePortableData(filepath.Join(parent, "chzzk-dock.exe")); err == nil || dir != "" {
		t.Fatalf("portable got fallback directory %q, err=%v", dir, err)
	}
}
