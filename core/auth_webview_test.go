package core

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/pkg/edge"
)

const (
	testCookieAUT = "stale_aut_value"
	testCookieSES = "stale_ses_value"
	testCookieJST = "trusted_2fa_device_token"
)

func TestAuthWebviewHelper(t *testing.T) {
	role := os.Getenv("CHZZK_AUTH_TEST_ROLE")
	if role == "" {
		return
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procCoInitializeEx := ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize := ole32DLL.NewProc("CoUninitialize")
	hr, _, _ := procCoInitializeEx.Call(0, 0x2 /* COINIT_APARTMENTTHREADED */)
	if hr == 0 || hr == 1 /* S_FALSE */ {
		defer procCoUninitialize.Call()
	}

	switch role {
	case "memory_target":
		runMemoryTargetHelper(t)
	case "run_login_webview":
		if testURL := os.Getenv("CHZZK_TEST_LOGIN_URL"); testURL != "" {
			orig := loginURL
			loginURL = testURL
			defer func() { loginURL = orig }()
		}
		RunLoginWebview()
	case "seed_cookies":
		runSeedCookiesHelper(t, true)
	case "seed_jst_only":
		runSeedCookiesHelper(t, false)
	case "simulate_login_capture":
		runSimulateLoginCaptureHelper(t)
	case "check_profile_cookies":
		runCheckProfileCookiesHelper(t, false)
	case "run_startup_purge_and_check":
		runCheckProfileCookiesHelper(t, true)
	default:
		t.Fatalf("unknown CHZZK_AUTH_TEST_ROLE: %q", role)
	}
}

// safeCallGetCookiesForTest queries cookies without releasing listPtr (the COM [in] parameter owned by WebView2).
func safeCallGetCookiesForTest(cm *edge.ICoreWebView2CookieManager, uri string, keepAlive *[]*combridge.ComObject[iCoreWebView2GetCookiesCompletedHandler], onDone func(uintptr, error)) error {
	uriUTF16, err := syscall.UTF16PtrFromString(uri)
	if err != nil {
		return err
	}

	handlerObj := &cookiesCompletedHandler{onDone: onDone}
	comPtr := combridge.New[iCoreWebView2GetCookiesCompletedHandler](handlerObj)
	*keepAlive = append(*keepAlive, comPtr)

	vtablePtr := *(*uintptr)(unsafe.Pointer(cm))
	vtable := (*[10]uintptr)(unsafe.Pointer(vtablePtr))
	getCookiesProc := vtable[5]

	hr, _, _ := syscall.SyscallN(
		getCookiesProc,
		uintptr(unsafe.Pointer(cm)),
		uintptr(unsafe.Pointer(uriUTF16)),
		comPtr.Ref(),
	)
	runtime.KeepAlive(uriUTF16)
	if hr != 0 {
		return syscall.Errno(hr)
	}
	return nil
}

// safeExtractNamedCookies reads NID_AUT, NID_SES, NID_JST from listPtr WITHOUT releasing listPtr itself.
func safeExtractNamedCookies(listPtr uintptr, found map[string]string) {
	if listPtr == 0 {
		return
	}
	vtablePtr := *(*uintptr)(unsafe.Pointer(listPtr))
	vtable := (*[10]uintptr)(unsafe.Pointer(vtablePtr))

	var count uint32
	hr, _, _ := syscall.SyscallN(vtable[3], listPtr, uintptr(unsafe.Pointer(&count)))
	if hr != 0 || count == 0 {
		return
	}

	for i := uint32(0); i < count; i++ {
		var cookiePtr uintptr
		hr, _, _ := syscall.SyscallN(vtable[4], listPtr, uintptr(i), uintptr(unsafe.Pointer(&cookiePtr)))
		if hr != 0 || cookiePtr == 0 {
			continue
		}

		cookieVtablePtr := *(*uintptr)(unsafe.Pointer(cookiePtr))
		cookieVtable := (*[15]uintptr)(unsafe.Pointer(cookieVtablePtr))

		var namePtr, valPtr *uint16
		syscall.SyscallN(cookieVtable[3], cookiePtr, uintptr(unsafe.Pointer(&namePtr)))
		syscall.SyscallN(cookieVtable[4], cookiePtr, uintptr(unsafe.Pointer(&valPtr)))

		cName := ""
		cVal := ""
		if namePtr != nil {
			cName = syscall.UTF16ToString((*[4096]uint16)(unsafe.Pointer(namePtr))[:])
			procCoTaskMemFree.Call(uintptr(unsafe.Pointer(namePtr)))
		}
		if valPtr != nil {
			cVal = syscall.UTF16ToString((*[4096]uint16)(unsafe.Pointer(valPtr))[:])
			procCoTaskMemFree.Call(uintptr(unsafe.Pointer(valPtr)))
		}

		switch cName {
		case "NID_AUT", "NID_SES", "NID_JST":
			if cVal != "" {
				found[cName] = cVal
			}
		}

		syscall.SyscallN(cookieVtable[2], cookiePtr)
	}
}

func runHelperWebview(t *testing.T, fn func(hwnd syscall.Handle, chromium *edge.Chromium, cm *edge.ICoreWebView2CookieManager, keepAlive *[]*combridge.ComObject[iCoreWebView2GetCookiesCompletedHandler])) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	appData := os.Getenv("LOCALAPPDATA")
	if appData == "" {
		t.Fatal("LOCALAPPDATA must be set in helper")
	}
	profileDir := filepath.Join(appData, "ChzzkObsDock", "webview_profile")
	if err := os.MkdirAll(profileDir, 0755); err != nil {
		t.Fatalf("mkdir profileDir: %v", err)
	}

	className, _ := syscall.UTF16PtrFromString("ChzzkAuthTestHelperWindow")
	title, _ := syscall.UTF16PtrFromString("Auth Test Helper")
	hInst, _, _ := procGetModuleHandleW.Call(0)

	const timerSafetyID = 9001
	wndProc := syscall.NewCallback(func(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) uintptr {
		switch msg {
		case WM_TIMER_WV:
			if wParam == timerSafetyID {
				procKillTimer.Call(uintptr(hwnd), timerSafetyID)
				procDestroyWindow.Call(uintptr(hwnd))
				return 0
			}
		case WM_CLOSE_WV:
			procKillTimer.Call(uintptr(hwnd), timerSafetyID)
			procDestroyWindow.Call(uintptr(hwnd))
			return 0
		case WM_DESTROY_WV:
			procKillTimer.Call(uintptr(hwnd), timerSafetyID)
			procPostQuitMessage.Call(0)
			return 0
		}
		ret, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
		return ret
	})

	wc := WNDCLASSW{
		Style:         0x0003,
		LpfnWndProc:   wndProc,
		HInstance:     syscall.Handle(hInst),
		LpszClassName: className,
	}
	procRegisterClassW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		0x00CF0000,
		100, 100, 320, 240,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		t.Fatal("CreateWindowExW failed in helper")
	}

	chromium := edge.NewChromium()
	chromium.DataPath = profileDir
	chromium.AdditionalBrowserArgs = GetSharedBrowserArgs()
	var embedErr error
	chromium.SetErrorCallback(func(err error) {
		embedErr = err
		procPostMessageW.Call(hwnd, WM_CLOSE_WV, 0, 0)
	})
	if !chromium.Embed(hwnd) || embedErr != nil {
		procDestroyWindow.Call(hwnd)
		t.Fatalf("WebView2 Embed failed in helper: %v", embedErr)
	}

	cm, err := chromium.GetCookieManager()
	if err != nil || cm == nil {
		procDestroyWindow.Call(hwnd)
		t.Fatalf("GetCookieManager failed: %v", err)
	}
	defer cm.Release()

	procSetTimer.Call(hwnd, timerSafetyID, 12000, 0)

	var keepAlive []*combridge.ComObject[iCoreWebView2GetCookiesCompletedHandler]
	fn(syscall.Handle(hwnd), chromium, cm, &keepAlive)

	var m MSG
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	runtime.KeepAlive(keepAlive)
}

func runSeedCookiesHelper(t *testing.T, includeSession bool) {
	t.Helper()
	runHelperWebview(t, func(hwnd syscall.Handle, _ *edge.Chromium, cm *edge.ICoreWebView2CookieManager, keepAlive *[]*combridge.ComObject[iCoreWebView2GetCookiesCompletedHandler]) {
		expires := float64(time.Now().Add(24 * time.Hour).Unix())
		seed := []struct {
			name string
			val  string
		}{
			{"NID_JST", testCookieJST},
		}
		if includeSession {
			seed = append(seed,
				struct{ name, val string }{"NID_AUT", testCookieAUT},
				struct{ name, val string }{"NID_SES", testCookieSES},
			)
		}
		for _, item := range seed {
			c, err := cm.CreateCookie(item.name, item.val, ".naver.com", "/")
			if err != nil || c == nil {
				t.Fatalf("CreateCookie(%s) failed: %v", item.name, err)
			}
			_ = c.PutIsSecure(true)
			_ = c.PutIsHttpOnly(true)
			_ = c.PutExpires(expires)
			if err := cm.AddOrUpdateCookie(c); err != nil {
				c.Release()
				t.Fatalf("AddOrUpdateCookie(%s) failed: %v", item.name, err)
			}
			c.Release()
		}

		// Barrier GetCookies on chzzk.naver.com & nid.naver.com to flush IPC and confirm persistence
		found := make(map[string]string)
		pending := 2
		onQuery := func(listPtr uintptr, err error) {
			if err == nil {
				safeExtractNamedCookies(listPtr, found)
			}
			pending--
			if pending == 0 {
				fmt.Printf("SEEDED:aut=%s:ses=%s:jst=%s\n", found["NID_AUT"], found["NID_SES"], found["NID_JST"])
				procPostMessageW.Call(uintptr(hwnd), WM_CLOSE_WV, 0, 0)
			}
		}
		if err := safeCallGetCookiesForTest(cm, "https://chzzk.naver.com", keepAlive, onQuery); err != nil {
			t.Fatalf("seed GetCookies chzzk failed: %v", err)
		}
		if err := safeCallGetCookiesForTest(cm, "https://nid.naver.com", keepAlive, onQuery); err != nil {
			t.Fatalf("seed GetCookies nid failed: %v", err)
		}
	})
}

func runSimulateLoginCaptureHelper(t *testing.T) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body>login</body></html>"))
	}))
	defer ts.Close()

	origURL := loginURL
	origHook := onLoginWebviewStartedForTest
	loginURL = ts.URL
	onLoginWebviewStartedForTest = func(c *edge.Chromium) {
		cm, err := c.GetCookieManager()
		if err != nil || cm == nil {
			t.Errorf("GetCookieManager in simulate hook failed: %v", err)
			return
		}
		defer cm.Release()
		expires := float64(time.Now().Add(24 * time.Hour).Unix())
		for _, item := range []struct{ name, val string }{
			{"NID_AUT", "fresh_aut_value"},
			{"NID_SES", "fresh_ses_value"},
		} {
			ck, err := cm.CreateCookie(item.name, item.val, ".naver.com", "/")
			if err != nil || ck == nil {
				t.Errorf("CreateCookie(%s) failed: %v", item.name, err)
				continue
			}
			_ = ck.PutIsSecure(true)
			_ = ck.PutIsHttpOnly(true)
			_ = ck.PutExpires(expires)
			_ = cm.AddOrUpdateCookie(ck)
			ck.Release()
		}
	}
	defer func() {
		loginURL = origURL
		onLoginWebviewStartedForTest = origHook
	}()

	RunLoginWebview()
}

func runCheckProfileCookiesHelper(t *testing.T, runPurgeFirst bool) {
	t.Helper()
	runHelperWebview(t, func(hwnd syscall.Handle, _ *edge.Chromium, cm *edge.ICoreWebView2CookieManager, keepAlive *[]*combridge.ComObject[iCoreWebView2GetCookiesCompletedHandler]) {
		if runPurgeFirst {
			purgeSessionCookiesSync(cm, 2*time.Second)
		}
		found := make(map[string]string)
		pending := 2
		onQuery := func(listPtr uintptr, err error) {
			if err == nil {
				safeExtractNamedCookies(listPtr, found)
			}
			pending--
			if pending == 0 {
				prefix := "COOKIES"
				if runPurgeFirst {
					prefix = "PURGE_CHECK"
				}
				fmt.Printf("%s:aut=%s:ses=%s:jst=%s\n", prefix, found["NID_AUT"], found["NID_SES"], found["NID_JST"])
				procPostMessageW.Call(uintptr(hwnd), WM_CLOSE_WV, 0, 0)
			}
		}
		if err := safeCallGetCookiesForTest(cm, "https://chzzk.naver.com", keepAlive, onQuery); err != nil {
			t.Fatalf("check GetCookies chzzk failed: %v", err)
		}
		if err := safeCallGetCookiesForTest(cm, "https://nid.naver.com", keepAlive, onQuery); err != nil {
			t.Fatalf("check GetCookies nid failed: %v", err)
		}
	})
}

func newIsolatedEnv(t *testing.T, localAppData, credTarget, role string) []string {
	t.Helper()
	env := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "LOCALAPPDATA=") ||
			strings.HasPrefix(upper, "CHZZK_CRED_TARGET=") ||
			strings.HasPrefix(upper, "CHZZK_AUTH_TEST_ROLE=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"LOCALAPPDATA="+localAppData,
		"CHZZK_CRED_TARGET="+credTarget,
		"CHZZK_AUTH_TEST_ROLE="+role,
	)
	return env
}

func runHelperCommand(t *testing.T, localAppData, credTarget, role string, timeout time.Duration) (string, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable failed: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestAuthWebviewHelper$")
	cmd.Env = newIsolatedEnv(t, localAppData, credTarget, role)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func parseCookieLine(output, prefix string) (aut, ses, jst string, ok bool) {
	sc := bufio.NewScanner(strings.NewReader(output))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, prefix+":") {
			continue
		}
		rest := strings.TrimPrefix(line, prefix+":")
		parts := strings.Split(rest, ":")
		for _, p := range parts {
			if k, v, found := strings.Cut(p, "="); found {
				switch k {
				case "aut":
					aut = v
				case "ses":
					ses = v
				case "jst":
					jst = v
				}
			}
		}
		return aut, ses, jst, true
	}
	return "", "", "", false
}

func closeWindowForPID(pid uint32, className string) bool {
	enumWindows := user32.NewProc("EnumWindows")
	getWindowThreadProcessId := user32.NewProc("GetWindowThreadProcessId")
	getClassNameW := user32.NewProc("GetClassNameW")

	var closed bool
	cb := syscall.NewCallback(func(hwnd uintptr, lParam uintptr) uintptr {
		var wPid uint32
		getWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&wPid)))
		if wPid != pid {
			return 1
		}
		var clsBuf [256]uint16
		n, _, _ := getClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
		if n > 0 && syscall.UTF16ToString(clsBuf[:n]) == className {
			procPostMessageW.Call(hwnd, WM_CLOSE_WV, 0, 0)
			closed = true
			return 0
		}
		return 1
	})
	enumWindows.Call(cb, 0)
	return closed
}

func startAndObserveLoginWebview(t *testing.T, localAppData, credTarget string, observeDuration time.Duration) (output string, exitCode int, exitedEarly bool, elapsed time.Duration) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable failed: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestAuthWebviewHelper$")
	cmd.Env = newIsolatedEnv(t, localAppData, credTarget, "run_login_webview")

	var outBuf strings.Builder
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe failed: %v", err)
	}
	cmd.Stdout = pw
	cmd.Stderr = pw

	start := time.Now()
	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		t.Fatalf("start login helper failed: %v", err)
	}
	_ = pw.Close()

	readDone := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		for {
			n, rErr := pr.Read(buf)
			if n > 0 {
				outBuf.Write(buf[:n])
			}
			if rErr != nil {
				break
			}
		}
		_ = pr.Close()
		close(readDone)
	}()

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	select {
	case waitErr := <-waitDone:
		elapsed = time.Since(start)
		exitedEarly = true
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		} else if waitErr != nil {
			exitCode = -1
		}
		select {
		case <-readDone:
		case <-time.After(1 * time.Second):
		}
		return outBuf.String(), exitCode, true, elapsed
	case <-time.After(observeDuration):
		elapsed = time.Since(start)
	}

	// Survived observation window: ask the window to close gracefully via WM_CLOSE
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if closeWindowForPID(uint32(cmd.Process.Pid), "ChzzkLoginWindowClass") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	select {
	case <-waitDone:
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		<-waitDone
		exitCode = -1
		t.Errorf("login window did not exit gracefully after WM_CLOSE; killed PID %d", cmd.Process.Pid)
	}

	select {
	case <-readDone:
	case <-time.After(1 * time.Second):
	}
	return outBuf.String(), exitCode, false, elapsed
}

func TestLoginWebviewSurvivesCookiePollTimer(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	localAppData := t.TempDir()
	t.Cleanup(func() { time.Sleep(400 * time.Millisecond) })
	credTarget := "ChzzkObsDock/TestLoginCrash_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	defer CredDelete(credTarget)

	output, exitCode, exitedEarly, elapsed := startAndObserveLoginWebview(t, localAppData, credTarget, 3500*time.Millisecond)
	if exitedEarly {
		t.Fatalf("login webview exited prematurely after %v (exitCode=%d / 0x%X)\n--- subprocess output ---\n%s",
			elapsed, exitCode, uint32(exitCode), output)
	}
	if exitCode != 0 {
		t.Fatalf("login webview exited non-zero after WM_CLOSE (exitCode=%d / 0x%X)\n--- subprocess output ---\n%s",
			exitCode, uint32(exitCode), output)
	}
}

func TestLoginWebviewStaleCookiesNotCapturedAndPurged(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	localAppData := t.TempDir()
	t.Cleanup(func() { time.Sleep(400 * time.Millisecond) })
	credTarget := "ChzzkObsDock/TestStaleCookie_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	defer CredDelete(credTarget)

	seedOut, err := runHelperCommand(t, localAppData, credTarget, "seed_cookies", 15*time.Second)
	if err != nil {
		t.Fatalf("seed_cookies failed: %v\n%s", err, seedOut)
	}

	checkOut, err := runHelperCommand(t, localAppData, credTarget, "check_profile_cookies", 15*time.Second)
	if err != nil {
		t.Fatalf("check_profile_cookies before login failed: %v\n%s", err, checkOut)
	}
	aut, ses, jst, ok := parseCookieLine(checkOut, "COOKIES")
	if !ok || aut != testCookieAUT || ses != testCookieSES || jst != testCookieJST {
		t.Fatalf("pre-seeded cookies mismatch: ok=%v aut=%q ses=%q jst=%q\noutput:\n%s", ok, aut, ses, jst, checkOut)
	}

	// Verify startup purge behavior immediately (without sleeping)
	purgeOut, err := runHelperCommand(t, localAppData, credTarget, "run_startup_purge_and_check", 15*time.Second)
	if err != nil {
		t.Fatalf("run_startup_purge_and_check failed: %v\n%s", err, purgeOut)
	}
	pAut, pSes, pJst, pOk := parseCookieLine(purgeOut, "PURGE_CHECK")
	if !pOk {
		t.Fatalf("missing PURGE_CHECK output:\n%s", purgeOut)
	}
	if pAut != "" || pSes != "" {
		t.Errorf("startup purge left stale session cookies immediately after purge: aut=%q ses=%q", pAut, pSes)
	}
	if pJst != testCookieJST {
		t.Errorf("startup purge damaged 2FA token NID_JST: got %q want %q", pJst, testCookieJST)
	}

	// Re-seed so we test the actual RunLoginWebview() end-to-end with stale cookies present
	seedOut2, err := runHelperCommand(t, localAppData, credTarget, "seed_cookies", 15*time.Second)
	if err != nil {
		t.Fatalf("second seed_cookies failed: %v\n%s", err, seedOut2)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body>login</body></html>"))
	}))
	defer ts.Close()
	t.Setenv("CHZZK_TEST_LOGIN_URL", ts.URL)

	output, exitCode, exitedEarly, elapsed := startAndObserveLoginWebview(t, localAppData, credTarget, 3500*time.Millisecond)
	sessions := CredReadSessions(credTarget)
	if len(sessions) > 0 {
		t.Fatalf("stale cookies were captured into Credential Manager: %+v\n--- subprocess output ---\n%s", sessions, output)
	}
	if exitedEarly {
		t.Fatalf("login webview exited early with stale cookies after %v (exitCode=%d / 0x%X)\n--- output ---\n%s",
			elapsed, exitCode, uint32(exitCode), output)
	}
	if exitCode != 0 {
		t.Fatalf("login webview exited non-zero (exitCode=%d / 0x%X)\n--- output ---\n%s",
			exitCode, uint32(exitCode), output)
	}

	afterOut, err := runHelperCommand(t, localAppData, credTarget, "check_profile_cookies", 15*time.Second)
	if err != nil {
		t.Fatalf("check_profile_cookies after login failed: %v\n%s", err, afterOut)
	}
	aAut, aSes, aJst, aOk := parseCookieLine(afterOut, "COOKIES")
	if !aOk || aAut != "" || aSes != "" || aJst != testCookieJST {
		t.Fatalf("expected NID_AUT/NID_SES cleared and NID_JST preserved after login window, got ok=%v aut=%q ses=%q jst=%q\n%s",
			aOk, aAut, aSes, aJst, afterOut)
	}
}

func TestLoginWebviewCleansSessionCookiesAfterCaptureWhilePreserving2FA(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	localAppData := t.TempDir()
	t.Cleanup(func() { time.Sleep(400 * time.Millisecond) })
	credTarget := "ChzzkObsDock/TestPointACleanup_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	defer CredDelete(credTarget)

	seedOut, err := runHelperCommand(t, localAppData, credTarget, "seed_jst_only", 15*time.Second)
	if err != nil {
		t.Fatalf("seed_jst_only failed: %v\n%s", err, seedOut)
	}

	simOut, err := runHelperCommand(t, localAppData, credTarget, "simulate_login_capture", 15*time.Second)
	if err != nil {
		t.Fatalf("simulate_login_capture failed: %v\n%s", err, simOut)
	}

	sessions := CredReadSessions(credTarget)
	if len(sessions) != 1 || sessions[0].NidAut != "fresh_aut_value" || sessions[0].NidSes != "fresh_ses_value" {
		t.Fatalf("expected captured session in Credential Manager, got %+v\noutput:\n%s", sessions, simOut)
	}

	afterOut, err := runHelperCommand(t, localAppData, credTarget, "check_profile_cookies", 15*time.Second)
	if err != nil {
		t.Fatalf("check_profile_cookies after capture failed: %v\n%s", err, afterOut)
	}
	aAut, aSes, aJst, aOk := parseCookieLine(afterOut, "COOKIES")
	if !aOk || aAut != "" || aSes != "" || aJst != testCookieJST {
		t.Fatalf("expected [Point A] to clear NID_AUT/NID_SES while preserving NID_JST, got ok=%v aut=%q ses=%q jst=%q\n%s",
			aOk, aAut, aSes, aJst, afterOut)
	}
}

func allocCoTaskUTF16(s string) uintptr {
	u16, _ := syscall.UTF16FromString(s)
	size := uintptr(len(u16) * 2)
	procAlloc := ole32DLL.NewProc("CoTaskMemAlloc")
	ptr, _, _ := procAlloc.Call(size)
	if ptr == 0 {
		return 0
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
	copy(dst, u16)
	return ptr
}

func TestCookieListCallbackDoesNotReleaseList(t *testing.T) {
	type fakeCookie struct {
		vtbl         *[15]uintptr
		name         string
		val          string
		releaseCount int
	}
	type fakeList struct {
		vtbl         *[10]uintptr
		cookies      []*fakeCookie
		releaseCount int
	}

	cookieMap := make(map[uintptr]*fakeCookie)
	listMap := make(map[uintptr]*fakeList)

	var cookieVtbl [15]uintptr
	cookieVtbl[2] = syscall.NewCallback(func(this uintptr) uintptr {
		if c := cookieMap[this]; c != nil {
			c.releaseCount++
		}
		return 0
	})
	cookieVtbl[3] = syscall.NewCallback(func(this uintptr, outPtr uintptr) uintptr {
		if c := cookieMap[this]; c != nil && outPtr != 0 {
			*(*uintptr)(unsafe.Pointer(outPtr)) = allocCoTaskUTF16(c.name)
		}
		return 0
	})
	cookieVtbl[4] = syscall.NewCallback(func(this uintptr, outPtr uintptr) uintptr {
		if c := cookieMap[this]; c != nil && outPtr != 0 {
			*(*uintptr)(unsafe.Pointer(outPtr)) = allocCoTaskUTF16(c.val)
		}
		return 0
	})

	var listVtbl [10]uintptr
	listVtbl[2] = syscall.NewCallback(func(this uintptr) uintptr {
		if l := listMap[this]; l != nil {
			l.releaseCount++
		}
		return 0
	})
	listVtbl[3] = syscall.NewCallback(func(this uintptr, countPtr uintptr) uintptr {
		if l := listMap[this]; l != nil && countPtr != 0 {
			*(*uint32)(unsafe.Pointer(countPtr)) = uint32(len(l.cookies))
		}
		return 0
	})
	listVtbl[4] = syscall.NewCallback(func(this uintptr, idx uintptr, outPtr uintptr) uintptr {
		if l := listMap[this]; l != nil && outPtr != 0 && int(idx) < len(l.cookies) {
			*(*uintptr)(unsafe.Pointer(outPtr)) = uintptr(unsafe.Pointer(l.cookies[int(idx)]))
		}
		return 0
	})

	c1 := &fakeCookie{vtbl: &cookieVtbl, name: "NID_JST", val: "keep_2fa"}
	c2 := &fakeCookie{vtbl: &cookieVtbl, name: "NID_AUT", val: "aut_token_123"}
	c3 := &fakeCookie{vtbl: &cookieVtbl, name: "NID_SES", val: "ses_token_456"}
	cookieMap[uintptr(unsafe.Pointer(c1))] = c1
	cookieMap[uintptr(unsafe.Pointer(c2))] = c2
	cookieMap[uintptr(unsafe.Pointer(c3))] = c3

	list := &fakeList{
		vtbl:    &listVtbl,
		cookies: []*fakeCookie{c1, c2, c3},
	}
	listPtr := uintptr(unsafe.Pointer(list))
	listMap[listPtr] = list

	aut, ses, found := inspectCookies(listPtr)
	if !found || aut != "aut_token_123" || ses != "ses_token_456" {
		t.Fatalf("unexpected inspectCookies result: found=%v aut=%q ses=%q", found, aut, ses)
	}
	if list.releaseCount != 0 {
		t.Fatalf("ICoreWebView2CookieList [in] parameter must NOT be released by callback, got releaseCount=%d", list.releaseCount)
	}
	for i, c := range list.cookies {
		if c.releaseCount != 1 {
			t.Fatalf("cookie[%d] (%s) expected releaseCount=1, got %d", i, c.name, c.releaseCount)
		}
	}
}
