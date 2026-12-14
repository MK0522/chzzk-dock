package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"chzzk-dock/core"
	"golang.org/x/sys/windows"
)

//go:embed ui/*
var embeddedUI embed.FS

//go:embed ui/main-dock/index.html
var embeddedHTML []byte

//go:embed ui/overlay-settings/manager.html
var embeddedOverlayManager []byte

//go:embed ui/stats-dock/index.html
var embeddedStatsHTML []byte

//go:embed ui/mini-dock/index.html
var embeddedMiniHTML []byte

//go:embed icon.ico
var embeddedAppIcon []byte

//go:embed docs/icon.png
var embeddedAppIconPNG []byte

//go:embed scripts/chzzk_dock_launcher.lua
var embeddedLauncherScript []byte

//go:embed versioninfo.json
var embeddedVersionInfo []byte

var appVersionLoadErr error

func parseAppVersionFromJSON(raw []byte) (string, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var vi struct {
		StringFileInfo struct {
			ProductVersion string `json:"ProductVersion"`
		} `json:"StringFileInfo"`
	}
	if err := json.Unmarshal(raw, &vi); err != nil {
		return "v0.0.0-dev", err
	}
	ver := strings.TrimSpace(vi.StringFileInfo.ProductVersion)
	if ver == "" {
		return "v0.0.0-dev", fmt.Errorf("ProductVersion이 비어 있음")
	}
	if !strings.HasPrefix(ver, "v") && !strings.HasPrefix(ver, "V") {
		return "v" + ver, nil
	}
	return ver, nil
}

func loadAppVersionFromEmbed() string {
	ver, err := parseAppVersionFromJSON(embeddedVersionInfo)
	appVersionLoadErr = err
	return ver
}

// ============================================================
//
//	CHZZK OBS Dock Server (Modular Architecture)
//
// ============================================================
const (
	DEFAULT_HTTP_PORT = 8081
	USER_AGENT        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

var (
	APP_VERSION         = loadAppVersionFromEmbed()
	activeHttpPort      = DEFAULT_HTTP_PORT
	isFallbackPort      = false
	portFallbackReason  = ""
	webviewProcess      *exec.Cmd
	webviewWaitCh       chan struct{}
	webviewLock         sync.Mutex
	trayInstance        *core.PureWinTrayIcon
	httpClient = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     90 * time.Second,
		},
	}
	chzzkApiBaseURL     = "https://api.chzzk.naver.com"
	naverGameApiBaseURL = "https://comm-api.game.naver.com"
)

func sendBytes(w http.ResponseWriter, body []byte, status int, contentType string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func sendJSON(w http.ResponseWriter, data interface{}, status int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

var (
	renderedHTMLCache []byte
	renderedHTMLOnce  sync.Once
	globalMutexHandle uintptr
	restartExecutor   = startReplacement
	runtimeAppVersion = APP_VERSION
)

func getRenderedHTML() []byte {
	renderedHTMLOnce.Do(func() {
		renderedHTMLCache = bytes.ReplaceAll(embeddedHTML, []byte("{{APP_VERSION}}"), []byte(runtimeAppVersion))
		renderedHTMLCache = bytes.ReplaceAll(renderedHTMLCache, []byte("{{DOCK_INSTANCE}}"), []byte(serverInstanceID))
		renderedHTMLCache = renderOverlayManager(renderedHTMLCache)
	})
	return renderedHTMLCache
}

func renderOverlayManager(page []byte) []byte {
	return bytes.ReplaceAll(page, []byte("{{OVERLAY_MANAGER}}"), embeddedOverlayManager)
}

// handleDiskTotal: GET /api/disk-total?drive=C (또는 D)
func handleDiskTotal(w http.ResponseWriter, r *http.Request) {
	drive := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("drive")))
	if drive == "" || len(drive) > 1 || drive[0] < 'A' || drive[0] > 'Z' {
		drive = "C"
	}

	rootPath, err := windows.UTF16PtrFromString(drive + `:\`)
	if err != nil {
		sendJSON(w, map[string]string{"error": "invalid drive"}, http.StatusBadRequest)
		return
	}

	var totalBytes uint64
	if err := windows.GetDiskFreeSpaceEx(rootPath, nil, &totalBytes, nil); err != nil {
		sendJSON(w, map[string]string{"error": "failed to get disk size"}, http.StatusInternalServerError)
		return
	}

	sendJSON(w, map[string]interface{}{
		"totalBytes": totalBytes,
	}, http.StatusOK)
}

// handleOpenFolder: GET /api/open-folder?path=D:\Recordings
func handleOpenFolder(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		sendJSON(w, map[string]string{"error": "path is required"}, http.StatusBadRequest)
		return
	}
	cleanPath := filepath.Clean(path)
	isLocalDrive := len(cleanPath) >= 3 && cleanPath[1] == ':' && cleanPath[2] == '\\' && !strings.HasPrefix(cleanPath, `\\`)
	if !isLocalDrive && !core.IsConfiguredObsRecordDir(cleanPath) {
		sendJSON(w, map[string]string{"error": "로컬 드라이브 폴더 경로만 열 수 있습니다."}, http.StatusBadRequest)
		return
	}
	info, err := os.Stat(cleanPath)
	if err != nil || !info.IsDir() {
		sendJSON(w, map[string]string{"error": "유효한 폴더 경로가 아닙니다."}, http.StatusBadRequest)
		return
	}
	go func() {
		cmd := exec.Command("explorer.exe", cleanPath)
		if err := cmd.Start(); err == nil {
			_ = cmd.Process.Release()
		}
	}()
	sendJSON(w, map[string]string{"status": "ok"}, http.StatusOK)
}

func getTrayTooltip() string {
	return fmt.Sprintf("ChzzkDock-%s, port:%d", APP_VERSION, activeHttpPort)
}

var (
	user32DLL                    = syscall.NewLazyDLL("user32.dll")
	procAllowSetForegroundWindow = user32DLL.NewProc("AllowSetForegroundWindow")
)

func getLauncherScriptData() []byte {
	return embeddedLauncherScript
}

// setCORSHeaders: [SEC-01] CORS Origin 엄격한 화이트리스트 제한
func setCORSHeaders(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return
	}
	portStr := strconv.Itoa(activeHttpPort)
	isAllowed := (strings.HasPrefix(origin, "http://localhost:") && origin[len("http://localhost:"):] == portStr) ||
		(strings.HasPrefix(origin, "http://127.0.0.1:") && origin[len("http://127.0.0.1:"):] == portStr)
	if isAllowed {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With, X-ChzzkDock-Request-ID, X-ChzzkDock-Revision, X-ChzzkDock-Channel")
		w.Header().Set("Access-Control-Expose-Headers", "X-ChzzkDock-Revision, X-ChzzkDock-Fallback")
	}
}

// verifySessionUserStatus: 특정 세션 토큰으로 치지직 사용자 상태 검증 및 오류 코드 반환
func verifySessionUserStatus(aut, ses string) (channelID, channelName, profileImage, errCode, detail string, ok bool) {
	return verifySessionUserStatusCtx(context.Background(), aut, ses)
}

func verifySessionUserStatusCtx(ctx context.Context, aut, ses string) (channelID, channelName, profileImage, errCode, detail string, ok bool) {
	if aut == "" && ses == "" {
		return "", "", "", core.ErrAuthSessionExpired, "세션 쿠키 없음", false
	}
	st, err := core.FetchNaverUserStatus(ctx, naverGameApiBaseURL, aut, ses)
	if err != nil {
		if st.StatusCode == http.StatusOK {
			return "", "", "", core.ErrApiOtherError, fmt.Sprintf("응답 파싱 실패: %v", err), false
		}
		return "", "", "", core.ErrApiOtherError, fmt.Sprintf("통신 실패: %v", err), false
	}
	if st.StatusCode != http.StatusOK {
		code := core.ErrApiOtherError
		switch {
		case st.StatusCode == http.StatusUnauthorized:
			code = core.ErrApiUnauthorized
		case st.StatusCode == http.StatusForbidden:
			code = core.ErrApiPermissionWait
		case st.StatusCode >= 500:
			code = core.ErrApiServerDown
		}
		return "", "", "", code, fmt.Sprintf("HTTP %d", st.StatusCode), false
	}
	if !st.LoggedIn {
		return "", "", "", core.ErrAuthSessionExpired, "loggedIn=false (만료 또는 미인증 세션)", false
	}
	return st.UserIdHash, st.Nickname, st.ProfileImageUrl, "", "", true
}

// fetchSessionUserStatus: 특정 세션 토큰으로 치지직 사용자 상태 조회
func fetchSessionUserStatus(aut, ses string) (channelID, channelName, profileImage string, ok bool) {
	channelID, channelName, profileImage, _, _, ok = verifySessionUserStatus(aut, ses)
	return
}

// ============================================================
//
//	시스템 트레이 및 앱 생명주기 관리
//
// ============================================================
func exitApp() {
	core.DestroyDockWindow()
	if trayInstance != nil {
		trayInstance.Stop()
	}
	core.FinalizeSessionLog()
	os.Exit(0)
}

const restartParentEnv = "CHZZK_DOCK_RESTART_PARENT"
const reopenDockEnv = "CHZZK_DOCK_REOPEN_WINDOW"

// Start before closing either window. Both WM_CLOSE handlers can exit the process.
func startReplacement() error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}

	var cleanArgs []string
	for i := 1; i < len(os.Args); i++ {
		if (os.Args[i] == "--port" || os.Args[i] == "-p") && i+1 < len(os.Args) {
			i++
			continue
		}
		cleanArgs = append(cleanArgs, os.Args[i])
	}

	cmd := exec.Command(exePath, cleanArgs...)
	cmd.Env = append(os.Environ(), restartParentEnv+"="+strconv.Itoa(os.Getpid()),
		reopenDockEnv+"="+strconv.FormatBool(core.DockWindowVisible()))
	core.DetachFromJob(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// Wait before acquiring the single-instance mutex or opening the same WebView profile.
func waitForRestartParent() bool {
	parent := os.Getenv(restartParentEnv)
	reopen := os.Getenv(reopenDockEnv) == "true"
	os.Unsetenv(restartParentEnv)
	os.Unsetenv(reopenDockEnv)
	if parent == "" || parent != strconv.Itoa(os.Getppid()) {
		return false
	}
	core.WaitForProcessExit(uint32(os.Getppid()))
	return reopen
}

func runTray(silentMode, reopenDock bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// 1. 트레이 아이콘 인스턴스 생성 (트레이를 가장 먼저 띄워 UI 반응성을 즉시 확보)
	tray := core.NewPureWinTrayIcon(getTrayTooltip())
	tray.HeaderTitle = "CHZZK OBS Dock"
	tray.HeaderVersion = APP_VERSION
	tray.ThemeProvider = func() string {
		return core.LoadSettings().GetThemeMode()
	}
	trayInstance = tray

	// 2. 독 독립 윈도우(WebView2) 인스턴스 준비 (Lazy Init)
	// 포트 변경 직전에 보이던 창은 일반 시작 설정과 무관하게 복원한다.
	// - 팝업 열기가 꺼져 있으면 WebView2를 미리 띄우지 않아 백그라운드 메모리(~240MB) 절감
	showWindow := reopenDock || (!silentMode && core.GetPopupOnStart())
	core.EnsureDockWindow(activeHttpPort, APP_VERSION, showWindow)

	tray.StartNotificationTitle = "CHZZK OBS Dock"
	if isFallbackPort {
		tray.StartNotificationMsg = fmt.Sprintf("기본 포트 충돌로 임시 포트(%d)로 시작되었습니다.\n독 URL: http://localhost:%d", activeHttpPort, activeHttpPort)
	} else {
		tray.StartNotificationMsg = fmt.Sprintf("치지직 OBS 독 서버가 시작되었습니다.\n독 URL: http://localhost:%d", activeHttpPort)
	}

	tray.MenuItems = []core.MenuItem{
		{
			Label:    "독 팝업창 열기",
			IconKind: "dock",
			Callback: func() {
				core.ShowDockWindow()
			},
		},
		{
			Label:    "오버레이 설정",
			IconKind: "overlay",
			Callback: func() {
				core.ShowDockOverlaySettings()
			},
		},
		{
			Label:     "독 주소 복사",
			RightText: fmt.Sprintf("포트: %d", activeHttpPort),
			IconKind:  "copy",
			Callback: func() {
				core.CopyDockUrl(activeHttpPort)
			},
		},
		{IsSeparator: true},
		{
			Label:    "진단 및 로그",
			IconKind: "diag",
			SubItems: []core.MenuItem{
				{
					Label: "진단 리포트 복사",
					Callback: func() {
						_ = core.CopyLogsToClipboard()
					},
				},
				{
					Label: "로그 확인 (메모장)",
					Callback: func() {
						_ = core.ViewLogsInNotepad()
					},
				},
				{
					Label: "리모컨 로그 폴더",
					Callback: func() {
						if err := core.OpenRemoteLogDir(); os.IsNotExist(err) {
							tray.ShowNotification("리모컨 진단", "기록이 없습니다. 리모컨에서 문제를 재현한 뒤 다시 열어 주세요.")
						} else if err != nil {
							tray.ShowErrorNotification("리모컨 진단", "최근 기록을 저장하지 못했거나 로그 폴더를 열 수 없습니다.")
						}
					},
				},
				{
					Label: "오류·크래시 폴더",
					Callback: func() {
						_ = core.OpenLogDir()
					},
				},
			},
		},
		{IsSeparator: true},
		{
			Label:    "서버 종료",
			IconKind: "exit",
			Danger:   true,
			Callback: exitApp,
		},
	}

	tray.Run()
}

func showMessageBox(title, msg string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	procMessageBoxW := user32.NewProc("MessageBoxW")
	titlePtr, _ := syscall.UTF16PtrFromString(title)
	msgPtr, _ := syscall.UTF16PtrFromString(msg)
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(msgPtr)), uintptr(unsafe.Pointer(titlePtr)), 0x10)
}

// 창 클래스 이름만 믿고 다른 프로그램에 포커스 전환 권한을 주지 않는다.
func allowDockForeground(hwnd uintptr) {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid); err != nil || pid == 0 {
		return
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return
	}
	defer windows.CloseHandle(process)
	exe, err := os.Executable()
	if err != nil {
		return
	}
	path := make([]uint16, len(exe)+1)
	size := uint32(len(path))
	if windows.QueryFullProcessImageName(process, 0, &path[0], &size) == nil && strings.EqualFold(windows.UTF16ToString(path[:size]), exe) {
		procAllowSetForegroundWindow.Call(uintptr(pid))
	}
}

func activateExistingInstance(user32 *syscall.LazyDLL) {
	manual := len(os.Args) == 1
	attempts := 15
	if manual {
		attempts = 100 // 기존 프로세스가 뮤텍스만 얻고 트레이를 준비하는 동안 최대 약 3초 대기
	}
	dockClass, _ := syscall.UTF16PtrFromString("ChzzkDockWindowClass")
	trayClass, _ := syscall.UTF16PtrFromString("ChzzkPureTrayClass")
	find := user32.NewProc("FindWindowW")
	post := user32.NewProc("PostMessageW")
	msg := core.GetShowDockMessageId()
	for i := 0; msg != 0 && i < attempts; i++ {
		hwnd, _, _ := find.Call(uintptr(unsafe.Pointer(dockClass)), 0)
		if hwnd == 0 && manual {
			hwnd, _, _ = find.Call(uintptr(unsafe.Pointer(trayClass)), 0)
		}
		if hwnd != 0 {
			if manual {
				allowDockForeground(hwnd)
			}
			ok, _, err := post.Call(hwnd, uintptr(msg), 0, 0)
			if ok != 0 {
				return
			}
			if err == syscall.ERROR_ACCESS_DENIED {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if manual {
		showMessageBox("CHZZK OBS Dock", "실행 중인 앱에 창 열기 요청을 보내지 못했습니다. 트레이 아이콘을 더블클릭해 주세요.")
	}
}

// ============================================================
//  E단계: 서버 기동 서브루틴 및 압축된 Main 진입점
// ============================================================

func handleSubcommands() {
	if len(os.Args) <= 1 {
		return
	}
	cmd := os.Args[1]
	switch cmd {
	case "--link-viewer":
		core.StartParentWatchdog()
		if target, err := io.ReadAll(io.LimitReader(os.Stdin, core.MaxWebLinkLength+1)); err == nil {
			core.RunLinkViewer(string(target))
		}
		os.Exit(0)
	case "--login", "-l":
		core.StartParentWatchdog()
		core.RunLoginWebview()
		os.Exit(0)
	case "--remote", "-r":
		core.StartParentWatchdog()
		channelId := ""
		if len(os.Args) > 2 {
			channelId = strings.TrimSpace(os.Args[2])
		}
		core.RunRemoteWebview(channelId)
		os.Exit(0)
	case "--custom-remote":
		core.StartParentWatchdog()
		port := DEFAULT_HTTP_PORT
		if len(os.Args) > 2 {
			if p, err := strconv.Atoi(strings.TrimSpace(os.Args[2])); err == nil && p > 0 {
				port = p
			}
		}
		core.RunCustomRemoteWebview(port)
		os.Exit(0)
	case "--chat", "-c", "--chat-overlay":
		core.StartParentWatchdog()
		channelId := ""
		if len(os.Args) > 2 {
			channelId = strings.TrimSpace(os.Args[2])
		}
		if os.Args[1] == "--chat-overlay" {
			layerID := "chzzk"
			if len(os.Args) > 3 {
				layerID = os.Args[3]
			}
			preview := len(os.Args) > 4 && os.Args[4] == "--preview"
			if err := core.RunOverlayLayerWithOptions(channelId, layerID, preview); err != nil {
				core.LogError("[Chat Overlay] %v", err)
			}
		} else {
			core.RunChatWebview(channelId)
		}
		os.Exit(0)
	case "--install-script":
		targetDir := ""
		var cleanupFiles []string
		for i := 2; i < len(os.Args); i++ {
			arg := os.Args[i]
			if arg == "--cleanup" && i+1 < len(os.Args) {
				cleanupFiles = append(cleanupFiles, strings.Trim(os.Args[i+1], `"`))
				i++
				continue
			}
			if targetDir == "" {
				targetDir = strings.Trim(arg, `"`)
			}
		}
		if targetDir == "" {
			targetDir, _ = core.DetectObsScriptsDir()
			if targetDir == "" {
				os.Exit(1)
			}
		}
		if strings.ContainsAny(targetDir, "\"\r\n") || !filepath.IsAbs(targetDir) {
			os.Exit(1)
		}
		scriptData := getLauncherScriptData()
		scriptData = core.PrepareLauncherScriptWithExePath(scriptData)
		if _, _, err := core.WriteLauncherScriptAndCleanup(targetDir, scriptData, cleanupFiles); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
}

func isSilentMode() bool {
	for _, arg := range os.Args[1:] {
		if arg == "--silent" || arg == "--background" || arg == "-s" {
			return true
		}
	}
	return false
}

func isObsLaunchMode() bool {
	for _, arg := range os.Args[1:] {
		if arg == "--obs-launch" || arg == "--from-obs" {
			return true
		}
	}
	return false
}

func acquireSingleInstanceMutex(silentMode bool, user32 *syscall.LazyDLL) {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	mutexName := `Local\ChzzkDock`
	mutexNamePtr, _ := syscall.UTF16PtrFromString(mutexName)
	mutexHandle, _, errCall := kernel32.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(mutexNamePtr)))
	globalMutexHandle = mutexHandle

	errno, isErrno := errCall.(syscall.Errno)
	// 183: ERROR_ALREADY_EXISTS, 5: ERROR_ACCESS_DENIED (관리자 OBS 실행 인스턴스를 일반 사용자가 감지한 경우)
	// [Ponytail/YAGNI] 새 라이브러리 추가 없이 기존 core.IsProcessRunning으로 2차 검증하여 유령 핸들로 인한 오종료 방지
	if isErrno && (errno == 183 || (errno == 5 && core.IsProcessRunning("chzzk-dock.exe"))) {
		if silentMode || isObsLaunchMode() {
			releaseSingleInstanceMutex()
			os.Exit(0)
		}
		core.LogInfo("[Main] 치지직 독 인스턴스가 이미 실행 중입니다. 기존 인스턴스 독 화면을 최상단으로 활성화합니다.")
		activateExistingInstance(user32)
		releaseSingleInstanceMutex()
		os.Exit(0)
	}
}

func releaseSingleInstanceMutex() {
	if globalMutexHandle != 0 {
		kernel32 := syscall.NewLazyDLL("kernel32.dll")
		kernel32.NewProc("CloseHandle").Call(globalMutexHandle)
		globalMutexHandle = 0
	}
}

func initWatchdog(silentMode bool) {
	enableWatchdog := true
	for _, arg := range os.Args[1:] {
		if arg == "--no-watchdog" || arg == "--standalone" {
			enableWatchdog = false
			break
		}
	}
	if enableWatchdog {
		core.StartObsWatchdog(silentMode, isObsLaunchMode())
	}
}

func triggerStartupSessionCheck() {
	go func() {
		cfg := core.LoadConfig()
		if cfg.NidAut == "" {
			return
		}
		cid, refreshed := core.CheckAndRefreshSessionOnStartup(cfg.NidAut, cfg.NidSes)
		if cid == "" && refreshed {
			cfg = core.LoadConfig()
			if fetched, _, _, ok := fetchSessionUserStatus(cfg.NidAut, cfg.NidSes); ok {
				cid = fetched
			}
		}
		if cid != "" {
			SetCachedActiveChannelId(cid)
		}
	}()
}

func parseCliPort() int {
	for i := 1; i < len(os.Args); i++ {
		if (os.Args[i] == "--port" || os.Args[i] == "-p") && i+1 < len(os.Args) {
			var p int
			if _, err := fmt.Sscanf(os.Args[i+1], "%d", &p); err == nil && core.ValidDockPort(p) {
				return p
			}
		}
	}
	return 0
}

func bindServerListener(cliPort int, silentMode bool, user32 *syscall.LazyDLL) net.Listener {
	targetPort := DEFAULT_HTTP_PORT
	if cliPort > 0 {
		targetPort = cliPort
	} else {
		targetPort = core.GetConfiguredPort()
		if !core.ValidDockPort(targetPort) {
			targetPort = DEFAULT_HTTP_PORT
		}
	}

	addr := fmt.Sprintf("127.0.0.1:%d", targetPort)
	listener, err := net.Listen("tcp", addr)
	activeHttpPort = targetPort

	if err != nil {
		pid, procName := core.FindProcessUsingPort(targetPort)
		if procName == "" {
			procName = "알 수 없는 프로그램"
		}

		if strings.EqualFold(procName, "chzzk-dock.exe") || strings.EqualFold(procName, "chzzk-dock") || strings.EqualFold(procName, "chzzk-obs-dock.exe") {
			core.LogInfo("[Main] 포트(%d)를 점유 중인 프로세스가 이미 chzzk-dock (PID: %d)입니다. 기존 창을 활성화합니다.", targetPort, pid)
			if silentMode || isObsLaunchMode() {
				os.Exit(0)
			}
			activateExistingInstance(user32)
			os.Exit(0)
		}

		errCode := core.ErrBenDefaultPortCollision
		if targetPort != DEFAULT_HTTP_PORT {
			errCode = core.ErrBenCustomPortCollision
		}
		core.LogWarn("[Main] [%s] 지정 포트(%d)가 타 프로그램 '%s'(PID: %d)에 의해 사용 중입니다 (%v). 안전한 대체 포트를 자동 할당합니다.", errCode, targetPort, procName, pid, err)

		fallbackPort, fallbackListener, fbErr := core.FindSafeFallbackPort()
		if fbErr != nil {
			core.LogError("[Main] [%s] 대체 포트 할당 실패: %v", core.ErrBenPortScanFailed, fbErr)
			showMessageBox("CHZZK OBS Dock - 안내", "포트 충돌 후 대체 가능한 안전 포트를 찾지 못했습니다.\n네트워크 환경을 확인한 후 다시 실행해 주세요.")
			os.Exit(1)
		}

		listener = fallbackListener
		activeHttpPort = fallbackPort
		isFallbackPort = true
		portFallbackReason = fmt.Sprintf("지정 포트(%d)가 '%s'(PID: %d)에 의해 사용 중이어서 안전한 임시 포트(%d)로 자동 전환되었습니다.", targetPort, procName, pid, fallbackPort)

		reasonHeader := fmt.Sprintf("기본 포트(%d)가 다른 프로그램에 의해 사용 중이어서\n", targetPort)
		occupantLine := fmt.Sprintf("• 점유 프로그램: %s (PID: %d)\n", procName, pid)
		if pid == 0 {
			reasonHeader = fmt.Sprintf("기본 포트(%d)가 Windows 시스템 예약 포트여서\n", targetPort)
			occupantLine = "• 원인: Windows 시스템 예약 포트와 충돌\n"
		}
		notifyMsg := fmt.Sprintf(
			"%s"+
				"안전한 임시 포트(%d)로 서버가 시작되었습니다.\n\n"+
				"%s"+
				"• 현재 독 주소: http://localhost:%d\n\n"+
				"OBS 브라우저 독 또는 웹 브라우저에서 위 새 주소로 접속해 주세요.\n"+
				"(독 설정 화면에서 원하시는 포트로 변경할 수 있습니다.)",
			reasonHeader, fallbackPort, occupantLine, fallbackPort,
		)
		go showMessageBox("CHZZK OBS Dock - 안내", notifyMsg)
	}

	return listener
}

func startHttpServer(listener net.Listener) {
	server := &http.Server{
		Handler:      buildRouter(),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	core.LogInfo("CHZZK OBS Dock Server (%s) 시작됨 (포트: %d, Fallback: %v)", APP_VERSION, activeHttpPort, isFallbackPort)
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  CHZZK OBS Dock Server (%s)\n", APP_VERSION)
	fmt.Printf("  HTTP (통합 방송 독) : http://localhost:%d\n", activeHttpPort)
	fmt.Println(strings.Repeat("=", 60))

	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			fmt.Printf("[HTTP Server Error] %v\n", err)
		}
	}()
}

// ============================================================
//
//	Main Entrypoint (간결한 시퀀스)
//
// ============================================================
func main() {
	reopenDock := waitForRestartParent()
	core.SetAppVersion(APP_VERSION)
	if appVersionLoadErr != nil {
		core.LogWarn("[Version] versioninfo.json 파싱 실패로 기본 버전(%s) 사용: %v", APP_VERSION, appVersionLoadErr)
	}
	core.SetEmbeddedIcon(embeddedAppIcon)
	core.OnShutdownCallback = exitApp
	handleSubcommands()

	core.SetDockShutdownCallback(exitApp)
	core.InitProcessJobObject()
	core.InitializeOverlayMode()
	core.OnAdPostponeHotkey = func() {
		globalAdMonitor.HandlePostponeHotkey()
	}

	silentMode := isSilentMode()
	user32 := syscall.NewLazyDLL("user32.dll")

	acquireSingleInstanceMutex(silentMode, user32)
	defer releaseSingleInstanceMutex()

	if err := core.InitSessionLog(); err != nil {
		core.LogWarn("[Logger] 세션 로그 캐시 초기화 실패: %v", err)
	}

	initWatchdog(silentMode)
	go core.CleanupLegacyArtifactsIfNeeded(APP_VERSION)
	triggerStartupSessionCheck()

	cliPort := parseCliPort()
	listener := bindServerListener(cliPort, silentMode, user32)

	startHttpServer(listener)
	globalAdMonitor.Start()
	go func() {
		layers, err := core.LoadOverlayLayers()
		if err != nil {
			core.LogWarn("[Chat Overlay] restore: %v", err)
			return
		}
		for _, layer := range layers {
			if !layer.Enabled {
				continue
			}
			if layer.ID == "chzzk" && layer.URL == "" && layer.RestoreChannel == "" {
				continue
			}
			if err := startToolWebview("--chat-overlay", layer.RestoreChannel, layer.ID); err != nil {
				core.LogWarn("[Chat Overlay] restore: %v", err)
			}
		}
	}()
	time.Sleep(150 * time.Millisecond)

	runTray(silentMode, reopenDock)
}


