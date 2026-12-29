package obs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseObsBitrateTargetSimple(t *testing.T) {
	dir := t.TempDir()
	ini := "[Output]\nMode=Simple\n[SimpleOutput]\nVBitrate=8000\nRecQuality=HQ\n"
	if err := os.WriteFile(filepath.Join(dir, "basic.ini"), []byte(ini), 0644); err != nil {
		t.Fatal(err)
	}

	got := ParseObsBitrateTargetFromDir(dir)
	if got.Mode != "Simple" {
		t.Fatalf("expected Simple mode, got %q", got.Mode)
	}
	if !got.Stream.Fixed || got.Stream.TargetKbps != 8000 {
		t.Fatalf("expected stream 8000 fixed, got %+v", got.Stream)
	}
	if got.Record.Fixed || got.Record.TargetKbps != 0 || got.Record.RateControl != "HQ" {
		t.Fatalf("expected record HQ non-fixed, got %+v", got.Record)
	}
}

func TestParseObsBitrateTargetAdvancedCQPAndStreamFallback(t *testing.T) {
	dir := t.TempDir()
	ini := "[Output]\nMode=Advanced\n[AdvOut]\nRecEncoder=obs_x264\n"
	if err := os.WriteFile(filepath.Join(dir, "basic.ini"), []byte(ini), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "streamEncoder.json"), []byte(`{"rate_control":"CBR","bitrate":6000}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "recordEncoder.json"), []byte(`{"rate_control":"CQP","cqp":18}`), 0644); err != nil {
		t.Fatal(err)
	}

	got := ParseObsBitrateTargetFromDir(dir)
	if got.Mode != "Advanced" {
		t.Fatalf("expected Advanced mode, got %q", got.Mode)
	}
	if !got.Stream.Fixed || got.Stream.TargetKbps != 6000 || got.Stream.RateControl != "CBR" {
		t.Fatalf("unexpected stream target: %+v", got.Stream)
	}
	if got.Record.Fixed || got.Record.TargetKbps != 0 || got.Record.RateControl != "CQP" {
		t.Fatalf("expected record CQP non-fixed, got %+v", got.Record)
	}

	// Test RecEncoder=none (Use stream encoder)
	iniUseStream := "[Output]\nMode=Advanced\n[AdvOut]\nRecEncoder=none\n"
	if err := os.WriteFile(filepath.Join(dir, "basic.ini"), []byte(iniUseStream), 0644); err != nil {
		t.Fatal(err)
	}
	got2 := ParseObsBitrateTargetFromDir(dir)
	if !got2.Record.Fixed || got2.Record.TargetKbps != 6000 {
		t.Fatalf("expected record to inherit stream 6000, got %+v", got2.Record)
	}
}

func TestResolveObsProfileDirRejectsTraversal(t *testing.T) {
	if _, ok := resolveObsProfileDir("../evil"); ok {
		t.Fatal("expected traversal path to be rejected")
	}
	if _, ok := resolveObsProfileDir(""); ok {
		t.Fatal("expected empty profile to be rejected")
	}
}

func TestIsConfiguredObsRecordDirAllowsConfiguredUNCAndRejectsUnknown(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)

	profileDir := filepath.Join(appData, "obs-studio", "basic", "profiles", "Default")
	if err := os.MkdirAll(profileDir, 0755); err != nil {
		t.Fatal(err)
	}
	ini := "[Output]\nMode=Simple\n[SimpleOutput]\nFilePath=//NAS-BOX/Recordings/CHZZK\n"
	if err := os.WriteFile(filepath.Join(profileDir, "basic.ini"), []byte(ini), 0644); err != nil {
		t.Fatal(err)
	}

	if !IsConfiguredObsRecordDir(`\\NAS-BOX\Recordings\CHZZK`) {
		t.Fatal("expected configured NAS UNC recording dir to be allowed")
	}
	if !IsConfiguredObsRecordDir(`\\NAS-BOX\Recordings\CHZZK\2026`) {
		t.Fatal("expected subdirectory of configured NAS UNC recording dir to be allowed")
	}
	if IsConfiguredObsRecordDir(`\\attacker.example\share`) {
		t.Fatal("expected unconfigured UNC path to be rejected")
	}
}

func TestIsPortableOBSRootAndConfigDir(t *testing.T) {
	for _, marker := range []string{"portable_mode.txt", "portable_mode", "obs_portable_mode.txt", "obs_portable_mode"} {
		t.Run(marker, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, marker), []byte("1"), 0600); err != nil {
				t.Fatal(err)
			}
			if !isPortableOBSRoot(root) {
				t.Fatalf("expected marker %q to be recognized as portable OBS", marker)
			}
			wantConfig := filepath.Join(root, "config", "obs-studio")
			if got := resolveObsConfigDir(root, t.TempDir()); got != wantConfig {
				t.Fatalf("resolveObsConfigDir=%q want %q", got, wantConfig)
			}
		})
	}
}
