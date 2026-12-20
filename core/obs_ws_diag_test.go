package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeFakeObsRoot(t *testing.T, root string) string {
	t.Helper()
	scriptsDir := filepath.Join(root, "core", "frontend-tools", "data", "scripts")
	if err := os.MkdirAll(scriptsDir, 0755); err != nil {
		t.Fatalf("mkdir scriptsDir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "bin", "64bit"), 0755); err != nil {
		t.Fatalf("mkdir bin: %v", err)
	}
	return scriptsDir
}

func writeFakeObsWsConfig(t *testing.T, configDir string, jsonContent string) {
	t.Helper()
	wsDir := filepath.Join(configDir, "plugin_config", "obs-websocket")
	if err := os.MkdirAll(wsDir, 0755); err != nil {
		t.Fatalf("mkdir wsDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "config.json"), []byte(jsonContent), 0644); err != nil {
		t.Fatalf("write config.json: %v", err)
	}
}

func TestDiagnoseObsWebSocket_NotDetected(t *testing.T) {
	diag := diagnoseObsWebSocket(obsDiagEnv{
		savedScriptsDir: filepath.Join(t.TempDir(), "missing", "scripts"),
		detectScripts:   func() (string, bool) { return "", false },
		appDataDir:      t.TempDir(),
	})
	if diag.Status != "obs_not_detected" {
		t.Fatalf("expected obs_not_detected, got %s", diag.Status)
	}
	if diag.ObsDetected || diag.ObsRunning {
		t.Fatalf("expected ObsDetected=false, ObsRunning=false, got %+v", diag)
	}
}

func TestDiagnoseObsWebSocket_NotRunningFromSavedScriptsDir(t *testing.T) {
	tmp := t.TempDir()
	obsRoot := filepath.Join(tmp, "CustomOBS")
	scriptsDir := makeFakeObsRoot(t, obsRoot)
	appData := filepath.Join(tmp, "AppData")
	writeFakeObsWsConfig(t, filepath.Join(appData, "obs-studio"), `{"server_enabled": true, "server_port": 4455, "auth_required": false}`)

	diag := diagnoseObsWebSocket(obsDiagEnv{
		savedScriptsDir: scriptsDir,
		detectScripts:   func() (string, bool) { return "", false },
		appDataDir:      appData,
	})
	if diag.Status != "obs_not_running" {
		t.Fatalf("expected obs_not_running, got %s (%+v)", diag.Status, diag)
	}
	if !diag.ObsDetected || diag.ObsInstallDir != obsRoot {
		t.Fatalf("expected detected ObsInstallDir %q, got %+v", obsRoot, diag)
	}
}

func TestDiagnoseObsWebSocket_DisabledAndPortCases(t *testing.T) {
	tmp := t.TempDir()
	obsRoot := filepath.Join(tmp, "OBS")
	scriptsDir := makeFakeObsRoot(t, obsRoot)
	appData := filepath.Join(tmp, "AppData")
	obsCfg := filepath.Join(appData, "obs-studio")

	// 1. server_enabled = false
	writeFakeObsWsConfig(t, obsCfg, `{"server_enabled": false, "server_port": 4455, "auth_required": false}`)
	diag := diagnoseObsWebSocket(obsDiagEnv{
		savedScriptsDir: scriptsDir,
		runningObsPID:   100,
		runningObsPath:  filepath.Join(obsRoot, "bin", "64bit", "obs64.exe"),
		appDataDir:      appData,
	})
	if diag.Status != "ws_disabled" {
		t.Fatalf("expected ws_disabled, got %s", diag.Status)
	}

	// 2. port occupied by another process
	writeFakeObsWsConfig(t, obsCfg, `{"server_enabled": true, "server_port": 4455, "auth_required": false}`)
	diag = diagnoseObsWebSocket(obsDiagEnv{
		savedScriptsDir: scriptsDir,
		runningObsPID:   100,
		appDataDir:      appData,
		probePort: func(port int) (bool, uint32, string) {
			return true, 7777, "otherapp.exe"
		},
	})
	if diag.Status != "port_occupied" || diag.PortOwnerPID != 7777 || diag.PortOwnerName != "otherapp.exe" {
		t.Fatalf("expected port_occupied with PID 7777, got %+v", diag)
	}

	// 3. not listening + OBS log Listen failed
	logsDir := filepath.Join(obsCfg, "logs")
	if err := os.MkdirAll(logsDir, 0755); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "2026-12-06 20-13-35.txt"), []byte("20:13:38.004: [obs-websocket] [WebSocketServer::Start] Listen failed: denied\n"), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	diag = diagnoseObsWebSocket(obsDiagEnv{
		savedScriptsDir: scriptsDir,
		runningObsPID:   100,
		appDataDir:      appData,
		probePort: func(port int) (bool, uint32, string) {
			return false, 0, ""
		},
	})
	if diag.Status != "ws_not_listening" || !strings.Contains(diag.Hint, "winnat") {
		t.Fatalf("expected ws_not_listening with winnat hint, got %+v", diag)
	}

	// 4. auth_required = true while listening
	writeFakeObsWsConfig(t, obsCfg, `{"server_enabled": true, "server_port": 4455, "auth_required": true}`)
	diag = diagnoseObsWebSocket(obsDiagEnv{
		savedScriptsDir: scriptsDir,
		runningObsPID:   100,
		appDataDir:      appData,
		probePort: func(port int) (bool, uint32, string) {
			return true, 100, "obs64.exe"
		},
	})
	if diag.Status != "auth_required" {
		t.Fatalf("expected auth_required, got %s", diag.Status)
	}

	// 5. configured non-default port is listening
	writeFakeObsWsConfig(t, obsCfg, `{"server_enabled": true, "server_port": 4456, "auth_required": false}`)
	diag = diagnoseObsWebSocket(obsDiagEnv{
		savedScriptsDir: scriptsDir,
		runningObsPID:   100,
		appDataDir:      appData,
		probePort: func(port int) (bool, uint32, string) {
			if port != 4456 {
				t.Fatalf("expected probe on 4456, got %d", port)
			}
			return true, 100, "obs64.exe"
		},
	})
	if diag.Status != "ws_listening" || diag.ConfiguredPort != 4456 {
		t.Fatalf("expected ws_listening on 4456, got %+v", diag)
	}

	// 6. ws_listening on 4455 (portable config test)
	portableCfgDir := filepath.Join(obsRoot, "config", "obs-studio")
	writeFakeObsWsConfig(t, portableCfgDir, `{"server_enabled": true, "server_port": 4455, "auth_required": false}`)
	diag = diagnoseObsWebSocket(obsDiagEnv{
		savedScriptsDir: scriptsDir,
		runningObsPID:   100,
		runningObsPath:  filepath.Join(obsRoot, "bin", "64bit", "obs64.exe"),
		appDataDir:      appData,
		probePort: func(port int) (bool, uint32, string) {
			return true, 100, "obs64.exe"
		},
	})
	if diag.Status != "ws_listening" || diag.ObsConfigDir != portableCfgDir {
		t.Fatalf("expected ws_listening with portable config, got %+v", diag)
	}
}
