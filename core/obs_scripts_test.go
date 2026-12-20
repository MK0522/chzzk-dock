package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStrictObsScriptsSelection(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "obs-studio")
	modern := filepath.Join(root, "core", "frontend-tools", "data", "scripts")
	legacy := filepath.Join(root, "data", "obs-plugins", "frontend-tools", "scripts")
	guessed := filepath.Join(parent, "core", "frontend-tools", "data", "scripts")
	for _, path := range []string{modern, legacy, guessed, filepath.Join(root, "bin", "64bit")} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "64bit", "obs64.exe"), []byte("fixture"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		chosen   string
		major    int
		expected string
	}{
		{"parent v33 ignores false sibling", parent, 33, modern},
		{"parent v32 ignores false sibling", parent, 32, legacy},
		{"direct root v33", root, 33, modern},
		{"direct root v32", root, 32, legacy},
		{"direct scripts", legacy, 32, legacy},
		{"wrong old layout for v33 resolves to current", legacy, 33, modern},
		{"existing suffix alone is invalid", guessed, 33, ""},
		{"ambiguous unknown version is invalid", root, 0, ""},
		{"explicit existing scripts with unknown version", legacy, 0, legacy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version := func(string) int { return tc.major }
			if got := resolveExistingObsScriptsDir(tc.chosen, version); got != tc.expected {
				t.Fatalf("got %q; expected %q", got, tc.expected)
			}
		})
	}
	if err := os.Remove(modern); err != nil {
		t.Fatal(err)
	}
	if got := resolveExistingObsScriptsDir(parent, func(string) int { return 33 }); got != "" {
		t.Fatalf("expected missing modern path to fail, got %q", got)
	}
	oldLauncher := filepath.Join(legacy, "chzzk_dock_launcher.lua")
	if err := os.WriteFile(oldLauncher, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{guessed, modern, parent} {
		if _, _, err := WriteLauncherScriptAndCleanup(bad, []byte("wrong"), []string{oldLauncher}); err == nil {
			t.Fatalf("unexpected write to %q", bad)
		}
		if _, err := os.Stat(filepath.Join(bad, "chzzk_dock_launcher.lua")); !os.IsNotExist(err) {
			t.Fatalf("unexpected target state at %q: %v", bad, err)
		}
	}
	if _, err := os.Stat(modern); !os.IsNotExist(err) {
		t.Fatalf("target directory was recreated: %v", err)
	}
	if got, err := os.ReadFile(oldLauncher); err != nil || string(got) != "keep" {
		t.Fatalf("prior file was changed: %q %v", got, err)
	}
	if _, _, err := WriteLauncherScriptAndCleanup(legacy, []byte("ok"), nil); err != nil {
		t.Fatalf("valid existing scripts failed: %v", err)
	}
}

func TestCheckScriptStatusContentMismatch(t *testing.T) {
	scriptsDir := t.TempDir()
	templateScript := []byte("-- CHZZK Dock Launcher\nlocal SCRIPT_VERSION = 2\nlocal BAKED_EXE_PATH = \"\"\n")

	staleScript := []byte("-- CHZZK Dock Launcher\nlocal SCRIPT_VERSION = 2\nlocal BAKED_EXE_PATH = \"D:\\\\OldPath\\\\chzzk-dock.exe\"\n")
	targetFile := filepath.Join(scriptsDir, "chzzk_dock_launcher.lua")
	if err := os.WriteFile(targetFile, staleScript, 0644); err != nil {
		t.Fatalf("failed to write stale lua script: %v", err)
	}

	installed, needsUpdate, installedVer, latestVer := CheckScriptStatusWithVersion(scriptsDir, templateScript)
	if !installed {
		t.Fatalf("expected script to be detected as installed")
	}
	if installedVer != 2 || latestVer != 2 {
		t.Fatalf("expected installedVer=2, latestVer=2, got %d, %d", installedVer, latestVer)
	}
	if needsUpdate {
		t.Fatalf("expected needsUpdate=false when SCRIPT_VERSION matches even if BAKED_EXE_PATH differs")
	}

	expectedScript := PrepareLauncherScriptWithExePath(templateScript)
	if err := os.WriteFile(targetFile, expectedScript, 0644); err != nil {
		t.Fatalf("failed to write expected lua script: %v", err)
	}

	installed2, needsUpdate2, _, _ := CheckScriptStatusWithVersion(scriptsDir, templateScript)
	if !installed2 || needsUpdate2 {
		t.Fatalf("expected installed=true and needsUpdate=false for matching script, got installed=%v, needsUpdate=%v", installed2, needsUpdate2)
	}
}

func TestCheckScriptStatusWithVersion(t *testing.T) {
	for _, tc := range []struct {
		name, script      string
		installed, update bool
		version           int
	}{
		{"older", "local SCRIPT_VERSION = 2", true, true, 2},
		{"legacy", "-- legacy", true, true, 0},
		{"newer", "local SCRIPT_VERSION = 4", true, false, 4},
		{"missing", "", false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.installed {
				if err := os.WriteFile(filepath.Join(dir, "chzzk_dock_launcher.lua"), []byte(tc.script+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			installed, update, version, latest := CheckScriptStatusWithVersion(dir, []byte("local SCRIPT_VERSION = 3\n"))
			if installed != tc.installed || update != tc.update || version != tc.version || latest != 3 {
				t.Fatalf("installed=%v update=%v version=%d latest=%d", installed, update, version, latest)
			}
		})
	}
}

func TestResolveObsScriptsDirWithLuaFilePath(t *testing.T) {
	scriptsDir := filepath.Join(t.TempDir(), "data", "obs-plugins", "frontend-tools", "scripts")
	if err := os.MkdirAll(scriptsDir, 0755); err != nil {
		t.Fatal(err)
	}
	luaFile := filepath.Join(scriptsDir, "chzzk_dock_launcher.lua")
	if resolved := ResolveObsScriptsDir(luaFile); resolved != scriptsDir {
		t.Fatalf("expected %q, got %q", scriptsDir, resolved)
	}
}

func TestResolveObsScriptsDirWithExeFilePath(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "bin", "64bit")
	scriptsDir := filepath.Join(root, "core", "frontend-tools", "data", "scripts")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(scriptsDir, 0755); err != nil {
		t.Fatal(err)
	}
	exePath := filepath.Join(binDir, "obs64.exe")
	if err := os.WriteFile(exePath, []byte("mz"), 0644); err != nil {
		t.Fatal(err)
	}
	resolved := ResolveObsScriptsDir(exePath)
	if resolved != scriptsDir {
		t.Fatalf("expected %q, got %q", scriptsDir, resolved)
	}
}

func TestObsScriptCleanupCandidates(t *testing.T) {
	root := t.TempDir()
	oldDir := filepath.Join(root, "data", "obs-plugins", "frontend-tools", "scripts")
	newDir := filepath.Join(root, "core", "frontend-tools", "data", "scripts")
	customPrev := filepath.Join(t.TempDir(), "scripts")

	for _, d := range []string{oldDir, newDir, customPrev} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "chzzk_dock_launcher.lua"), []byte("-- lua"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	candidates := ObsScriptCleanupCandidates(newDir, customPrev)
	if len(candidates) < 2 {
		t.Fatalf("expected at least 2 cleanup candidates (oldDir & customPrev), got %v", candidates)
	}
	for _, c := range candidates {
		if filepath.Dir(c) == newDir {
			t.Fatalf("cleanup candidates must exclude newDir %q, got %v", newDir, candidates)
		}
	}
}

func TestInstallLauncherScriptRejectsQuoteAndDriveRoot(t *testing.T) {
	if _, err := InstallLauncherScriptToObs(`C:\obs" --cleanup "C:\Windows\win.ini`, []byte("-- lua")); err == nil {
		t.Fatalf("expected quote in customDir to be rejected")
	}
	if _, err := InstallLauncherScriptToObs(`C:\`, []byte("-- lua")); err == nil {
		t.Fatalf("expected drive root customDir to be rejected")
	}
}

func TestDetectObs33PathMigration(t *testing.T) {
	root := t.TempDir()
	newDir := filepath.Join(root, "core", "frontend-tools", "data", "scripts")
	oldDir := filepath.Join(root, "data", "obs-plugins", "frontend-tools", "scripts")

	if DetectObs33PathMigration(oldDir) {
		t.Fatalf("expected false when targetDir is legacy path")
	}
	if DetectObs33PathMigration(newDir) {
		t.Fatalf("expected false when no legacy script or previousDir exists")
	}
	if !DetectObs33PathMigration(newDir, oldDir) {
		t.Fatalf("expected true when previousDir is legacy path")
	}

	if err := os.MkdirAll(oldDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "chzzk_dock_launcher.lua"), []byte("-- lua"), 0644); err != nil {
		t.Fatal(err)
	}
	if !DetectObs33PathMigration(newDir) {
		t.Fatalf("expected true when legacy script exists on disk in same OBS root")
	}
}
