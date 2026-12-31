//go:build windows

package app

import (
	"chzzk-dock/internal/updater"
	"chzzk-dock/internal/obs"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"chzzk-dock/internal/core"
	"golang.org/x/sys/windows"
)

const (
	DEFAULT_HTTP_PORT = 8081
	USER_AGENT        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

func sendBytes(w http.ResponseWriter, body []byte, contentType string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func sendJSON(w http.ResponseWriter, data interface{}, status int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func (s *Server) handleDiskTotal(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) handleOpenFolder(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		sendJSON(w, map[string]string{"error": "path is required"}, http.StatusBadRequest)
		return
	}
	cleanPath := filepath.Clean(path)
	isLocalDrive := len(cleanPath) >= 3 && cleanPath[1] == ':' && cleanPath[2] == '\\' && !strings.HasPrefix(cleanPath, `\\`)
	if !isLocalDrive && !obs.IsConfiguredObsRecordDir(cleanPath) {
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

var (
	user32DLL                    = syscall.NewLazyDLL("user32.dll")
	procAllowSetForegroundWindow = user32DLL.NewProc("AllowSetForegroundWindow")
)

// setCORSHeaders: [SEC-01] CORS Origin 엄격한 화이트리스트 제한
func (s *Server) setCORSHeaders(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return
	}
	port := s.Port()
	var portStr string
	if port > 0 {
		portStr = strconv.Itoa(port)
	} else if _, p, err := net.SplitHostPort(r.Host); err == nil {
		portStr = p
	} else {
		return
	}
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
func (s *Server) verifySessionUserStatus(aut, ses string) (channelID, channelName, profileImage, errCode, detail string, ok bool) {
	return s.verifySessionUserStatusCtx(context.Background(), aut, ses)
}

func (s *Server) verifySessionUserStatusCtx(ctx context.Context, aut, ses string) (channelID, channelName, profileImage, errCode, detail string, ok bool) {
	if aut == "" && ses == "" {
		return "", "", "", core.ErrAuthSessionExpired, "세션 쿠키 없음", false
	}
	st, err := core.FetchNaverUserStatus(ctx, s.naverGameAPIBaseURL, aut, ses)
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
func (s *Server) fetchSessionUserStatus(aut, ses string) (channelID, channelName, profileImage string, ok bool) {
	channelID, channelName, profileImage, _, _, ok = s.verifySessionUserStatus(aut, ses)
	return
}

func (s *Server) exitApp() {
	s.exitOnce.Do(func() {
		s.Close()
		core.DestroyDockWindow()
		if s.trayInstance != nil {
			s.trayInstance.Stop()
		}
		core.FinalizeSessionLog()
		os.Exit(0)
	})
}

const restartParentEnv = "CHZZK_DOCK_RESTART_PARENT"
const reopenDockEnv = "CHZZK_DOCK_REOPEN_WINDOW"

// Start before closing either window. Both WM_CLOSE handlers can exit the process.
func startReplacement() error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}

	cmd := exec.Command(exePath, restartArgs(os.Args[1:])...)
	cmd.Env = append(os.Environ(), restartParentEnv+"="+strconv.Itoa(os.Getpid()),
		reopenDockEnv+"="+strconv.FormatBool(core.DockWindowVisible()))
	core.DetachFromJob(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func restartArgs(args []string) []string {
	var clean []string
	for i := 0; i < len(args); i++ {
		if (args[i] == "--port" || args[i] == "-p") && i+1 < len(args) {
			i++
			continue
		}
		if !updater.IsUpdateStartupArg(args[i]) {
			clean = append(clean, args[i])
		}
	}
	return clean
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

func startupNotificationMessage(port int, fallbackPort, enabled bool) string {
	if fallbackPort {
		return fmt.Sprintf("기본 포트 충돌로 임시 포트(%d)로 시작되었습니다.\n독 URL: http://localhost:%d", port, port)
	}
	if !enabled {
		return ""
	}
	return fmt.Sprintf("치지직 OBS 독 서버가 시작되었습니다.\n독 URL: http://localhost:%d", port)
}

func (s *Server) runTray(silentMode, reopenDock bool, updateReadyBy time.Time) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	activePort := s.Port()
	tray := core.NewPureWinTrayIcon(fmt.Sprintf("ChzzkDock-%s, port:%d", s.appVersion, activePort))
	tray.HeaderTitle = "CHZZK OBS Dock"
	tray.HeaderVersion = s.appVersion
	if s.globalMutexHandle != 0 && s.appVersionLoadErr == nil && len(os.Args) == 3 {
		tray.OnReady = func() {
			ctx, cancel := context.WithDeadline(context.Background(), updateReadyBy)
			defer cancel()
			client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			err := updater.ConfirmUpdateStartup(ctx, os.Args[1:], s.appVersion, func(ctx context.Context) bool {
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/update-status", activePort), nil)
				if err != nil {
					return false
				}
				req.Header.Set("X-Requested-With", "ChzzkDock")
				req.AddCookie(&http.Cookie{Name: core.DockSessionCookieName, Value: core.GetDockSessionToken()})
				resp, err := client.Do(req)
				if err != nil {
					return false
				}
				defer resp.Body.Close()
				var status struct {
					Code    int
					Version string
				}
				return resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 32768)).Decode(&status) == nil && status.Code == 200 && status.Version == s.appVersion
			})
			if err != nil {
				core.LogWarn("[Updater] 새 버전 시작 확인 실패: %v", err)
			} else if core.IsPortable() {
				go updater.CleanupPortableUpdateHelper(os.Args[1])
			}
		}
	}
	tray.ThemeProvider = func() string {
		return core.LoadSettings().GetThemeMode()
	}
	s.trayInstance = tray

	// 포트 변경 직전에 보이던 창은 일반 시작 설정과 무관하게 복원한다.
	showWindow := reopenDock || (!silentMode && core.GetPopupOnStart())
	core.EnsureDockWindow(activePort, s.appVersion, showWindow)

	tray.StartNotificationTitle = "CHZZK OBS Dock"
	tray.StartNotificationMsg = startupNotificationMessage(activePort, s.isFallbackPort, core.LoadSettings().IsNotifyOnStartup())

	tray.MenuItems = []core.MenuItem{
		{
			Label:      "독 팝업창 열기",
			IconKind:   "dock",
			TrayThread: true,
			Callback: func() {
				core.ShowDockWindow()
			},
		},
		{
			Label:      "오버레이 설정",
			IconKind:   "overlay",
			TrayThread: true,
			Callback: func() {
				core.ShowDockOverlaySettings()
			},
		},
		{
			Label:     "독 주소 복사",
			RightText: fmt.Sprintf("포트: %d", activePort),
			IconKind:  "copy",
			Callback: func() {
				core.CopyDockUrl(activePort)
			},
		},
		{IsSeparator: true},
		{
			Label:      "진단 로그",
			IconKind:   "diag",
			TrayThread: true,
			Callback: func() {
				core.ShowDiagnosticLogWindow(activePort)
			},
		},
		{IsSeparator: true},
		{
			Label:    "서버 종료",
			IconKind: "exit",
			Danger:   true,
			Callback: s.exitApp,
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
	case "--collab-chat-window":
		core.StartParentWatchdog()
		if len(os.Args) == 5 {
			port, err := strconv.Atoi(os.Args[2])
			if err == nil {
				core.RunCollabChatWebview(port, os.Args[3], os.Args[4])
			}
		}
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

func (s *Server) acquireSingleInstanceMutex(silentMode bool, user32 *syscall.LazyDLL) {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	mutexName := `Local\ChzzkDock`
	mutexNamePtr, _ := syscall.UTF16PtrFromString(mutexName)
	mutexHandle, _, errCall := kernel32.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(mutexNamePtr)))
	s.globalMutexHandle = mutexHandle

	errno, isErrno := errCall.(syscall.Errno)
	// 183: ERROR_ALREADY_EXISTS, 5: ERROR_ACCESS_DENIED (관리자 OBS 실행 인스턴스를 일반 사용자가 감지한 경우)
	// 접근이 거부된 경우 실제 프로세스가 있는지도 확인한다.
	if isErrno && (errno == 183 || (errno == 5 && core.IsProcessRunning("chzzk-dock.exe"))) {
		if silentMode || isObsLaunchMode() {
			s.releaseSingleInstanceMutex()
			os.Exit(0)
		}
		core.LogInfo("[Main] 치지직 독 인스턴스가 이미 실행 중입니다. 기존 인스턴스 독 화면을 최상단으로 활성화합니다.")
		activateExistingInstance(user32)
		s.releaseSingleInstanceMutex()
		os.Exit(0)
	}
}

func (s *Server) releaseSingleInstanceMutex() {
	if s.globalMutexHandle != 0 {
		kernel32 := syscall.NewLazyDLL("kernel32.dll")
		kernel32.NewProc("CloseHandle").Call(s.globalMutexHandle)
		s.globalMutexHandle = 0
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

const sessionRefreshCooldown = 30 * time.Second

// tryRefreshActiveSession attempts to renew the active Naver session once using NID_AUT,
// serialized with a cooldown so concurrent expired requests hit Naver at most once.
func (s *Server) tryRefreshActiveSession(ctx context.Context, reason, failedSes string, bypassCooldown bool) bool {
	s.sessionRefreshMu.Lock()
	defer s.sessionRefreshMu.Unlock()

	s.dockAccountMu.RLock()
	if s.dockLoginPending() {
		s.dockAccountMu.RUnlock()
		return false
	}
	cfg := core.LoadConfig()
	_, startRev := s.dockAccountSnapshot()
	s.dockAccountMu.RUnlock()

	if strings.TrimSpace(cfg.NidAut) == "" {
		return false
	}
	// Another caller already renewed NID_SES while we waited on sessionRefreshMu.
	if failedSes != "" && cfg.NidSes != "" && cfg.NidSes != failedSes {
		return true
	}

	if !bypassCooldown &&
		s.lastSessionRefreshRev == startRev &&
		s.lastSessionRefreshAut == cfg.NidAut &&
		time.Since(s.lastSessionRefreshAttempt) < sessionRefreshCooldown {
		return false
	}

	s.lastSessionRefreshAttempt = time.Now()
	s.lastSessionRefreshRev = startRev
	s.lastSessionRefreshAut = cfg.NidAut

	newAut, newSes, err := core.RefreshNaverSessionTokens(cfg.NidAut)
	if err != nil {
		core.LogWarn("[Auth] 세션 자동 갱신 실패 (%s): %v", reason, err)
		return false
	}
	var cid string
	if fetched, _, _, _, _, ok := s.verifySessionUserStatusCtx(ctx, newAut, newSes); ok {
		cid = fetched
	}

	s.dockAccountMu.Lock()
	defer s.dockAccountMu.Unlock()
	if s.dockLoginPending() {
		return false
	}
	curCfg := core.LoadConfig()
	_, curRev := s.dockAccountSnapshot()
	if curRev != startRev || curCfg.NidAut != cfg.NidAut || curCfg.NidSes != cfg.NidSes {
		core.LogInfo("[Auth] 세션 갱신 중 계정 상태가 변경되어 결과를 반영하지 않습니다 (%s).", reason)
		return false
	}
	if !core.ReplaceSessionTokens(cfg.NidAut, cfg.NidSes, newAut, newSes, true) {
		core.LogWarn("[Auth] 갱신된 세션 제자리 저장 실패 (%s)", reason)
		return false
	}
	core.LogInfo("[Auth] 네이버 세션 자동 갱신 완료 (%s)", reason)
	if cid != "" {
		s.SetCachedActiveChannelId(cid)
	}
	// Record the post-refresh revision so concurrent callers respect the cooldown.
	_, latestRev := s.dockAccountSnapshot()
	s.lastSessionRefreshRev = latestRev
	s.lastSessionRefreshAut = newAut
	s.lastSessionRefreshAttempt = time.Now()
	return true
}

func (s *Server) triggerStartupSessionCheck() {
	go func() {
		// 잠금 안에서는 현재 활성 세션과 계정 리비전만 읽고 즉시 해제해 외부 네트워크 지연이 로컬 API를 막지 않도록 한다.
		s.dockAccountMu.RLock()
		if s.dockLoginPending() {
			s.dockAccountMu.RUnlock()
			return
		}
		cfg := core.LoadConfig()
		_, startRev := s.dockAccountSnapshot()
		s.dockAccountMu.RUnlock()

		if strings.TrimSpace(cfg.NidAut) == "" {
			return
		}

		var reason string
		needRefresh := strings.TrimSpace(cfg.NidSes) == ""
		if needRefresh {
			reason = "startup:missing-session"
			core.LogInfo("[Auth] 시작 시 활성 세션 쿠키 미존재 감지 -> 자동 갱신 시도")
		} else {
			st, err := core.FetchNaverUserStatus(context.Background(), s.naverGameAPIBaseURL, cfg.NidAut, cfg.NidSes)
			if err != nil {
				// 네트워크 일시 오류일 수 있으므로 무시
				return
			}
			switch {
			case st.StatusCode == http.StatusUnauthorized:
				reason = "startup:http-401"
				core.LogInfo("[Auth] 시작 시 세션 만료 감지 (HTTP 401) -> 자동 갱신 수행")
				needRefresh = true
			case st.StatusCode == http.StatusOK && st.LoggedIn:
				s.dockAccountMu.Lock()
				if !s.dockLoginPending() {
					curCfg := core.LoadConfig()
					_, curRev := s.dockAccountSnapshot()
					if curRev == startRev && curCfg.NidAut == cfg.NidAut && curCfg.NidSes == cfg.NidSes && st.UserIdHash != "" {
						s.SetCachedActiveChannelId(st.UserIdHash)
					}
				}
				s.dockAccountMu.Unlock()
				return
			case st.StatusCode == http.StatusOK && !st.LoggedIn:
				reason = "startup:logged-out"
				core.LogInfo("[Auth] 시작 시 세션 미인증 상태 감지 (loggedIn=false) -> 자동 갱신 수행")
				needRefresh = true
			default:
				core.LogWarn("[Auth] 시작 시 세션 확인 비정상 응답 (status=%d)", st.StatusCode)
				return
			}
		}

		if needRefresh {
			s.tryRefreshActiveSession(context.Background(), reason, cfg.NidSes, true)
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

func (s *Server) bindServerListener(cliPort int, silentMode bool, user32 *syscall.LazyDLL) net.Listener {
	var targetPort int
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
	s.SetPort(targetPort)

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
		s.SetPort(fallbackPort)
		s.isFallbackPort = true
		s.portFallbackReason = fmt.Sprintf("지정 포트(%d)가 '%s'(PID: %d)에 의해 사용 중이어서 안전한 임시 포트(%d)로 자동 전환되었습니다.", targetPort, procName, pid, fallbackPort)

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
				"플러그인으로 추가한 독은 자동으로 다시 연결됩니다.\n직접 등록한 브라우저 독은 새 주소로 변경해 주세요.\n"+
				"(독 설정 화면에서 원하시는 포트로 변경할 수 있습니다.)",
			reasonHeader, fallbackPort, occupantLine, fallbackPort,
		)
		go showMessageBox("CHZZK OBS Dock - 안내", notifyMsg)
	}

	return listener
}

func (s *Server) startHttpServer(listener net.Listener) {
	if err := core.InitDockSessionToken(); err != nil {
		core.LogError("[Security] 세션 토큰 생성 실패: %v", err)
		os.Exit(1)
	}
	server := &http.Server{
		Handler:      s.buildRouter(),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	activePort := s.Port()
	core.LogInfo("CHZZK OBS Dock Server (%s) 시작됨 (포트: %d, Fallback: %v)", s.appVersion, activePort, s.isFallbackPort)
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("  CHZZK OBS Dock Server (%s)\n", s.appVersion)
	fmt.Printf("  HTTP (통합 방송 독) : http://localhost:%d\n", activePort)
	fmt.Println(strings.Repeat("=", 60))

	go func() {
		defer s.Close()
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			fmt.Printf("[HTTP Server Error] %v\n", err)
		}
	}()
}

// Run starts the Windows dock with the resources embedded by the executable.
func Run(resources fs.FS) {
	if len(os.Args) > 1 && os.Args[1] == updater.PortableUpdateHelperFlag {
		os.Exit(updater.RunPortableUpdateHelper(os.Args[2:]))
	}
	updater.FinishPortableRollback()
	updateReadyBy := time.Now().Add(updater.UpdateStartupHealthTimeout)
	if err := core.InitPortableData(); err != nil {
		showMessageBox("CHZZK OBS Dock (포터블)", "실행 파일 옆 Data 폴더에 쓸 수 없습니다. 압축을 쓰기 가능한 위치에 풀고 다시 실행해 주세요.")
		os.Exit(1)
	}
	if len(os.Args) > 1 && (os.Args[1] == obs.OBSPluginInstallFlag || os.Args[1] == obs.OBSPluginUpgradeFlag) {
		if len(os.Args) != 2 {
			os.Exit(11)
		}
		os.Exit(obs.RunOBSPluginInstaller(os.Args[1] == obs.OBSPluginUpgradeFlag))
	}
	s := NewServer(ServerConfig{Resources: resources})
	s.notifyWindowTheme = s.postWindowTheme
	reopenDock := waitForRestartParent()
	core.SetAppVersion(s.appVersion)
	if s.appVersionLoadErr != nil {
		core.LogWarn("[Version] versioninfo.json 파싱 실패로 기본 버전(%s) 사용: %v", s.appVersion, s.appVersionLoadErr)
	}
	core.SetEmbeddedIcon(s.embeddedAppIcon)
	core.OnShutdownCallback = s.exitApp
	handleSubcommands()

	core.SetDockShutdownCallback(s.exitApp)
	core.InitProcessJobObject()
	core.InitializeOverlayMode()
	core.OnAdPostponeHotkey = s.adMonitor.HandlePostponeHotkey

	silentMode := isSilentMode()
	user32 := syscall.NewLazyDLL("user32.dll")

	s.acquireSingleInstanceMutex(silentMode, user32)
	defer s.releaseSingleInstanceMutex()

	if err := core.InitSessionLog(); err != nil {
		core.LogWarn("[Logger] 세션 로그 캐시 초기화 실패: %v", err)
	}

	initWatchdog(silentMode)
	if !core.IsPortable() {
		go updater.CleanupLegacyArtifactsIfNeeded(s.appVersion)
	}
	s.triggerStartupSessionCheck()

	cliPort := parseCliPort()
	listener := s.bindServerListener(cliPort, silentMode, user32)

	if !core.IsPortable() {
		s.enableDeckBridge()
	}
	defer s.Close()
	s.startHttpServer(listener)
	s.adMonitor.Start()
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
			if layer.RequiresChatChannel() && layer.RestoreChannel == "" {
				continue
			}
			if err := s.startToolWebview("--chat-overlay", layer.RestoreChannel, layer.ID); err != nil {
				core.LogWarn("[Chat Overlay] restore: %v", err)
			}
		}
	}()
	time.Sleep(150 * time.Millisecond)
	s.runTray(silentMode, reopenDock, updateReadyBy)
}
