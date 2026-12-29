package obs

import (
	"chzzk-dock/internal/core"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const DefaultObsWsPort = 4455

// ObsWsDiagnosis summarizes why Stats Dock cannot connect to OBS WebSocket.
type ObsWsDiagnosis struct {
	Status         string `json:"status"`
	ObsDetected    bool   `json:"obsDetected"`
	ObsRunning     bool   `json:"obsRunning"`
	ObsInstallDir  string `json:"obsInstallDir,omitempty"`
	ObsConfigDir   string `json:"obsConfigDir,omitempty"`
	ConfigFound    bool   `json:"configFound"`
	ServerEnabled  bool   `json:"serverEnabled"`
	ConfiguredPort int    `json:"configuredPort"`
	AuthRequired   bool   `json:"authRequired"`
	PortListening  bool   `json:"portListening"`
	PortOwnerPID   uint32 `json:"portOwnerPid,omitempty"`
	PortOwnerName  string `json:"portOwnerName,omitempty"`
	Title          string `json:"title"`
	Summary        string `json:"summary"`
	Hint           string `json:"hint"`
}

type obsWsConfigFile struct {
	ServerEnabled bool `json:"server_enabled"`
	ServerPort    int  `json:"server_port"`
	AuthRequired  bool `json:"auth_required"`
}

type obsDiagEnv struct {
	savedScriptsDir string
	runningObsPath  string
	runningObsPID   uint32
	detectScripts   func() (string, bool)
	appDataDir      string
	probePort       func(port int) (listening bool, ownerPID uint32, ownerName string)
}

func isObsProcessName(name string) bool {
	return strings.EqualFold(name, "obs64.exe") || strings.EqualFold(name, "obs32.exe")
}

func dirExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func fileExistsNonDir(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func isValidObsRootDir(root string) bool {
	if !dirExists(root) {
		return false
	}
	if core.DetectOBSMajorVersionFromRoot(root) > 0 {
		return true
	}
	for _, rel := range [][]string{
		{"core", "frontend-tools", "data", "scripts"},
		{"data", "obs-plugins", "frontend-tools", "scripts"},
		{"bin", "64bit"},
		{"bin", "32bit"},
	} {
		if dirExists(filepath.Join(append([]string{root}, rel...)...)) {
			return true
		}
	}
	return false
}

func probeLocalTcpPort(port int) (bool, uint32, string) {
	if port <= 0 || port > 65535 {
		return false, 0, ""
	}
	ownerPID, ownerName := core.FindListeningProcessUsingPort(port)
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		return true, ownerPID, ownerName
	}
	return ownerPID != 0, ownerPID, ownerName
}

func isPortableOBSRoot(root string) bool {
	if root == "" {
		return false
	}
	for _, name := range []string{"portable_mode.txt", "portable_mode", "obs_portable_mode.txt", "obs_portable_mode"} {
		marker := filepath.Join(root, name)
		if core.LocalWindowsPath(marker) && fileExistsNonDir(marker) {
			return true
		}
	}
	return false
}

func defaultObsDiagEnv() obsDiagEnv {
	st := core.LoadSettings()
	pid, _ := core.FindFirstProcessPID("obs64.exe", "obs32.exe")
	runningPath := ""
	if pid != 0 {
		runningPath = core.FindRunningObsPath()
	}
	return obsDiagEnv{
		savedScriptsDir: strings.TrimSpace(st.ObsScriptsDir),
		runningObsPath:  runningPath,
		runningObsPID:   pid,
		detectScripts:   core.DetectObsScriptsDir,
		appDataDir:      os.Getenv("APPDATA"),
		probePort:       probeLocalTcpPort,
	}
}

// DiagnoseObsWebSocket inspects OBS installation/process, obs-websocket config, and TCP port status.
func DiagnoseObsWebSocket() ObsWsDiagnosis {
	return diagnoseObsWebSocket(defaultObsDiagEnv())
}

func resolveObsRootFromEnv(env obsDiagEnv) string {
	// 1. 실행 중인 OBS 프로세스 경로
	if env.runningObsPath != "" {
		if root := core.DeriveObsRootDir(env.runningObsPath); isValidObsRootDir(root) {
			return root
		}
	}
	// 2. 앱 자동 시작(OBS 스크립트)에 저장된 경로
	if env.savedScriptsDir != "" && dirExists(env.savedScriptsDir) {
		if root := core.DeriveObsRootDir(env.savedScriptsDir); root != "" && dirExists(root) {
			return root
		}
	}
	// 3. 기본 OBS 자동 감지 경로
	if env.detectScripts != nil {
		if dir, ok := env.detectScripts(); ok && dir != "" {
			if root := core.DeriveObsRootDir(dir); isValidObsRootDir(root) {
				return root
			}
		}
	}
	return ""
}

func resolveObsConfigDir(obsRoot, appDataDir string) string {
	if obsRoot != "" {
		portableConfig := filepath.Join(obsRoot, "config", "obs-studio")
		if isPortableOBSRoot(obsRoot) ||
			fileExistsNonDir(filepath.Join(portableConfig, "plugin_config", "obs-websocket", "config.json")) {
			return portableConfig
		}
	}
	if appDataDir != "" {
		std := filepath.Join(appDataDir, "obs-studio")
		if dirExists(std) {
			return std
		}
	}
	return ""
}

func readObsWsConfig(configDir string) (obsWsConfigFile, bool) {
	if configDir == "" {
		return obsWsConfigFile{}, false
	}
	cfgPath := filepath.Join(configDir, "plugin_config", "obs-websocket", "config.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return obsWsConfigFile{}, false
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var cfg obsWsConfigFile
	if err := json.Unmarshal(data, &cfg); err != nil {
		return obsWsConfigFile{}, false
	}
	if cfg.ServerPort <= 0 || cfg.ServerPort > 65535 {
		cfg.ServerPort = DefaultObsWsPort
	}
	return cfg, true
}

func detectObsWsListenFailureInLogs(configDir string) bool {
	if configDir == "" {
		return false
	}
	logsDir := filepath.Join(configDir, "logs")
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return false
	}
	var logNames []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".txt") {
			logNames = append(logNames, e.Name())
		}
	}
	if len(logNames) == 0 {
		return false
	}
	sort.Strings(logNames)
	latestPath := filepath.Join(logsDir, logNames[len(logNames)-1])
	logFile, err := os.Open(latestPath)
	if err != nil {
		return false
	}
	defer logFile.Close()

	info, err := logFile.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	size := min(info.Size(), 256*1024)
	data := make([]byte, size)
	if _, err := logFile.ReadAt(data, info.Size()-size); err != nil {
		return false
	}
	return bytes.Contains(data, []byte("[WebSocketServer::Start] Listen failed"))
}

func diagnoseObsWebSocket(env obsDiagEnv) ObsWsDiagnosis {
	obsRunning := env.runningObsPID != 0 || env.runningObsPath != ""
	obsRoot := resolveObsRootFromEnv(env)
	configDir := resolveObsConfigDir(obsRoot, env.appDataDir)
	obsDetected := obsRunning || obsRoot != ""

	cfg, cfgFound := readObsWsConfig(configDir)
	port := DefaultObsWsPort
	if cfgFound && cfg.ServerPort > 0 && cfg.ServerPort <= 65535 {
		port = cfg.ServerPort
	}

	diag := ObsWsDiagnosis{
		ObsDetected:    obsDetected,
		ObsRunning:     obsRunning,
		ObsInstallDir:  obsRoot,
		ObsConfigDir:   configDir,
		ConfigFound:    cfgFound,
		ServerEnabled:  cfgFound && cfg.ServerEnabled,
		ConfiguredPort: port,
		AuthRequired:   cfgFound && cfg.AuthRequired,
	}

	// 1. OBS 설치 및 실행 모두 감지되지 않은 경우
	if !obsDetected {
		diag.Status = "obs_not_detected"
		diag.Title = "OBS Studio를 감지할 수 없습니다"
		diag.Summary = "실행 중인 OBS 프로세스와 OBS 설치 폴더를 찾지 못했습니다."
		diag.Hint = "OBS Studio가 설치되어 있는지 확인하고, 메인 독 [설정 → OBS 자동 시작]에서 OBS 폴더 위치를 지정해 주세요."
		return diag
	}

	// 2. OBS는 감지되었으나 현재 실행 중이 아닌 경우
	if !obsRunning {
		diag.Status = "obs_not_running"
		diag.Title = "OBS Studio가 실행 중이 아닙니다"
		diag.Summary = "OBS 설치 경로는 확인되었지만 실행 중인 OBS 프로세스(obs64.exe/obs32.exe)가 없습니다."
		diag.Hint = "OBS Studio를 실행한 뒤 잠시 기다리세요."
		return diag
	}

	// 3. OBS WebSocket 설정이 꺼져 있거나 설정 파일을 찾을 수 없는 경우
	if cfgFound && !cfg.ServerEnabled {
		diag.Status = "ws_disabled"
		diag.Title = "OBS WebSocket 서버가 꺼져 있습니다"
		diag.Summary = fmt.Sprintf("OBS 설정(포트 %d)에서 WebSocket 서버 활성화가 비활성화 상태입니다.", port)
		diag.Hint = "OBS 상단 메뉴 [도구 → WebSocket 서버 설정]에서 'WebSocket 서버 활성화'를 체크한 뒤 적용하세요."
		return diag
	}

	listening, ownerPID, ownerName := false, uint32(0), ""
	if env.probePort != nil {
		listening, ownerPID, ownerName = env.probePort(port)
	}
	diag.PortListening = listening
	diag.PortOwnerPID = ownerPID
	diag.PortOwnerName = ownerName

	// 4. 설정된 포트를 OBS가 아닌 다른 프로세스가 이미 점유 중인 경우
	if ownerPID != 0 && !isObsProcessName(ownerName) {
		procLabel := ownerName
		if procLabel == "" {
			procLabel = "알 수 없는 프로세스"
		}
		diag.Status = "port_occupied"
		diag.Title = fmt.Sprintf("포트 %d가 이미 사용 중입니다", port)
		diag.Summary = fmt.Sprintf("OBS WebSocket 포트(%d)를 다른 프로세스(%s, PID %d)가 점유하고 있습니다.", port, procLabel, ownerPID)
		diag.Hint = "점유 중인 프로그램을 종료하거나 OBS [도구 → WebSocket 서버 설정]에서 다른 포트로 변경해 주세요."
		return diag
	}

	// 5. 포트가 전혀 열려 있지 않은 경우 (OBS WebSocket 서버 시작 실패 또는 미오픈)
	if !listening {
		diag.Status = "ws_not_listening"
		diag.Title = fmt.Sprintf("OBS WebSocket 서버(포트 %d)가 열리지 않았습니다", port)
		if detectObsWsListenFailureInLogs(configDir) {
			diag.Summary = fmt.Sprintf("OBS 설정상 포트는 %d이지만 Windows 포트 예약/권한 충돌로 OBS가 소켓을 열지 못했습니다.", port)
			diag.Hint = "PC를 재부팅하거나 관리자 명령 프롬프트에서 'net stop winnat && net start winnat' 실행 후 OBS를 다시 시작하세요."
		} else if !cfgFound {
			diag.Summary = fmt.Sprintf("OBS WebSocket 설정 파일을 찾지 못했고 기본 포트 %d도 열려 있지 않습니다.", port)
			diag.Hint = "OBS [도구 → WebSocket 서버 설정]에서 서버 활성화와 포트(4455)를 확인한 뒤 적용하세요."
		} else {
			diag.Summary = fmt.Sprintf("OBS 설정상 WebSocket(포트 %d)은 켜져 있으나 실제로 포트가 열리지 않았습니다.", port)
			diag.Hint = "OBS를 재시작하거나 [도구 → WebSocket 서버 설정]에서 껐다 다시 켜 보세요."
		}
		return diag
	}

	// 6. 포트는 열려 있으나 비밀번호 인증이 켜져 있는 경우
	if diag.AuthRequired {
		diag.Status = "auth_required"
		diag.Title = "OBS WebSocket 인증이 켜져 있습니다"
		diag.Summary = fmt.Sprintf("OBS WebSocket(포트 %d)은 작동 중이지만 비밀번호 인증이 필요해 자동 연결할 수 없습니다.", port)
		diag.Hint = "OBS [도구 → WebSocket 서버 설정]에서 '인증 사용'을 해제하거나 통계 독 지원 모드를 확인하세요."
		return diag
	}

	// 7. 정상 리스닝 중
	diag.Status = "ws_listening"
	diag.Title = fmt.Sprintf("OBS WebSocket(포트 %d) 정상 작동 중", port)
	diag.Summary = fmt.Sprintf("OBS가 실행 중이며 포트 %d가 정상적으로 열려 있습니다.", port)
	diag.Hint = "잠시 기다리면 자동으로 재연결되며, 지속되면 OBS 독을 새로고침해 주세요."
	return diag
}
