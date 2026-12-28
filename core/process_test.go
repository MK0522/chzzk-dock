//go:build windows

package core

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestGetExecutableMajorVersionNonExistent(t *testing.T) {
	if got := getExecutableMajorVersion(""); got != 0 {
		t.Fatalf("expected 0 for empty path, got %d", got)
	}
	if got := getExecutableMajorVersion(filepath.Join(t.TempDir(), "missing.exe")); got != 0 {
		t.Fatalf("expected 0 for missing exe, got %d", got)
	}
}

func isPidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	const PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
	const STILL_ACTIVE = 259
	h, err := syscall.OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil || h == 0 {
		return false
	}
	defer syscall.CloseHandle(h)
	var exitCode uint32
	if err := syscall.GetExitCodeProcess(h, &exitCode); err != nil {
		return false
	}
	return exitCode == STILL_ACTIVE
}

func waitForPidState(pid int, wantAlive bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if isPidAlive(pid) == wantAlive {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return isPidAlive(pid) == wantAlive
}

// TestProcessLifecycleHelper: 실제 Windows 서브프로세스 트리(Parent / Child / SharedBrowser / Detached) 동작 검증용 헬퍼
func TestProcessLifecycleHelper(t *testing.T) {
	role := os.Getenv("CHZZK_TEST_PROCESS_ROLE")
	switch role {
	case "parent_shared_webview":
		InitProcessJobObject()
		exe, _ := os.Executable()

		// Child A (--remote 역할): 공유 브라우저 프로세스를 띄운 뒤 먼저 종료될 자식
		cmdA := exec.Command(exe, "-test.run=^TestProcessLifecycleHelper$")
		cmdA.Env = append(os.Environ(), "CHZZK_TEST_PROCESS_ROLE=child_spawning_shared")
		outA, _ := cmdA.StdoutPipe()
		_ = cmdA.Start()
		scA := bufio.NewScanner(outA)
		scA.Scan()
		sharedBrowserPid := scA.Text()

		// Child B (--chat 역할): 공유 브라우저 프로세스를 함께 사용하는 두 번째 자식
		cmdB := exec.Command(exe, "-test.run=^TestProcessLifecycleHelper$")
		cmdB.Env = append(os.Environ(), "CHZZK_TEST_PROCESS_ROLE=child_watcher")
		_ = cmdB.Start()

		fmt.Printf("PIDS:%d:%s:%d\n", cmdA.Process.Pid, sharedBrowserPid, cmdB.Process.Pid)
		for {
			time.Sleep(1 * time.Second)
		}

	case "child_spawning_shared":
		// 자식 프로세스는 개별 Job Object를 만들지 않고 StartParentWatchdog만 실행
		StartParentWatchdog()
		exe, _ := os.Executable()
		sharedCmd := exec.Command(exe, "-test.run=^TestProcessLifecycleHelper$")
		sharedCmd.Env = append(os.Environ(), "CHZZK_TEST_PROCESS_ROLE=shared_browser")
		_ = sharedCmd.Start()
		fmt.Printf("%d\n", sharedCmd.Process.Pid)
		for {
			time.Sleep(1 * time.Second)
		}

	case "shared_browser":
		for {
			time.Sleep(1 * time.Second)
		}

	case "child_watcher":
		StartParentWatchdog()
		for {
			time.Sleep(1 * time.Second)
		}

	case "parent_with_detached":
		InitProcessJobObject()
		exe, _ := os.Executable()

		// 일반 자식 프로세스 (--remote / --chat 역할)
		normalChild := exec.Command(exe, "-test.run=^TestProcessLifecycleHelper$")
		normalChild.Env = append(os.Environ(), "CHZZK_TEST_PROCESS_ROLE=child_watcher")
		_ = normalChild.Start()

		// 독립 프로세스 (인스톨러 / 자체 재시작 역할 -> DetachFromJob 적용)
		detachedChild := exec.Command(exe, "-test.run=^TestProcessLifecycleHelper$")
		detachedChild.Env = append(os.Environ(), "CHZZK_TEST_PROCESS_ROLE=shared_browser")
		DetachFromJob(detachedChild)
		_ = detachedChild.Start()

		fmt.Printf("PIDS:%d:%d\n", normalChild.Process.Pid, detachedChild.Process.Pid)
		for {
			time.Sleep(1 * time.Second)
		}

	case "ready_installer_tester":
		InitProcessJobObject()
		version := "v9.9.6"
		targetPath := getInstallerTempPath(version)
		defer os.Remove(targetPath)

		exe, _ := os.Executable()
		data, err := os.ReadFile(exe)
		if err != nil {
			fmt.Printf("READ_FAIL:%v\n", err)
			return
		}
		if err := os.WriteFile(targetPath, data, 0755); err != nil {
			fmt.Printf("WRITE_FAIL:%v\n", err)
			return
		}

		sum := sha256.Sum256(data)
		digest := "sha256:" + hex.EncodeToString(sum[:])

		err = executeUpdate(UpdateInfo{Channel: UpdateChannelStable, LatestVersion: version, AssetSize: int64(len(data)), AssetDigest: digest}, func() {
			fmt.Println("SHUTDOWN_CALLED")
		}, mockRegisteredRoute)
		if err != nil {
			fmt.Printf("EXEC_FAIL:%v\n", err)
			return
		}
		time.Sleep(3 * time.Second)
	}
}

func TestExecuteUpdateReadyInstallerLaunch(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable failed: %v", err)
	}

	cmd := exec.Command(exe, "-test.run=^TestProcessLifecycleHelper$")
	cmd.Env = append(os.Environ(), "CHZZK_TEST_PROCESS_ROLE=ready_installer_tester")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe failed: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start failed: %v", err)
	}

	var shutdownSeen bool
	var outputs []string
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		txt := strings.TrimSpace(sc.Text())
		outputs = append(outputs, txt)
		if txt == "SHUTDOWN_CALLED" {
			shutdownSeen = true
			break
		}
	}

	_ = cmd.Wait()

	if !shutdownSeen {
		t.Fatalf("expected onShutdown callback to be invoked, outputs: %v", outputs)
	}
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 0 {
		t.Fatalf("expected helper process to exit with code 0, got state: %v", cmd.ProcessState)
	}
}

func TestSharedWebViewIndividualCloseAndParentReap(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable failed: %v", err)
	}

	parentCmd := exec.Command(exe, "-test.run=^TestProcessLifecycleHelper$")
	parentCmd.Env = append(os.Environ(), "CHZZK_TEST_PROCESS_ROLE=parent_shared_webview")
	stdout, err := parentCmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe failed: %v", err)
	}
	if err := parentCmd.Start(); err != nil {
		t.Fatalf("parent start failed: %v", err)
	}
	defer func() {
		if parentCmd.Process != nil {
			_ = parentCmd.Process.Kill()
		}
	}()

	sc := bufio.NewScanner(stdout)
	var line string
	for sc.Scan() {
		txt := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(txt, "PIDS:") {
			line = txt
			break
		}
	}
	if line == "" {
		t.Fatalf("failed to read PIDS line from parent process")
	}
	parts := strings.Split(strings.TrimPrefix(line, "PIDS:"), ":")
	if len(parts) != 3 {
		t.Fatalf("unexpected PIDs output: %q", line)
	}
	childAPid, _ := strconv.Atoi(parts[0])
	sharedBrowserPid, _ := strconv.Atoi(parts[1])
	childBPid, _ := strconv.Atoi(parts[2])

	if !isPidAlive(childAPid) || !isPidAlive(sharedBrowserPid) || !isPidAlive(childBPid) {
		t.Fatalf("expected all child and shared browser processes to be alive initially")
	}

	// 1. 첫 번째 자식 창(Child A)만 닫기(종료) 시뮬레이션
	if pA, err := os.FindProcess(childAPid); err == nil {
		_ = pA.Kill()
	}
	if !waitForPidState(childAPid, false, 3*time.Second) {
		t.Fatalf("expected Child A (PID %d) to terminate", childAPid)
	}

	// Child A가 종료된 뒤에도 공유 브라우저 프로세스(sharedBrowserPid)와 다른 창(Child B)은 중단되지 않고 살아있어야 함!
	time.Sleep(250 * time.Millisecond)
	if !isPidAlive(sharedBrowserPid) {
		t.Fatalf("expected shared browser process (PID %d) to survive after closing Child A", sharedBrowserPid)
	}
	if !isPidAlive(childBPid) {
		t.Fatalf("expected sibling Child B (PID %d) to survive after closing Child A", childBPid)
	}

	// 2. 메인 서버(Parent) 강제 종료 시 남아있는 Child B와 공유 브라우저 프로세스 모두 즉시 자동 회수되어야 함
	_ = parentCmd.Process.Kill()
	if !waitForPidState(childBPid, false, 3*time.Second) {
		t.Fatalf("expected Child B (PID %d) to be automatically reaped when parent died", childBPid)
	}
	if !waitForPidState(sharedBrowserPid, false, 3*time.Second) {
		t.Fatalf("expected shared browser process (PID %d) to be automatically reaped when parent died", sharedBrowserPid)
	}
}

func TestDetachedInstallerAndRestartSurvivesParentTermination(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable failed: %v", err)
	}

	parentCmd := exec.Command(exe, "-test.run=^TestProcessLifecycleHelper$")
	parentCmd.Env = append(os.Environ(), "CHZZK_TEST_PROCESS_ROLE=parent_with_detached")
	stdout, err := parentCmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe failed: %v", err)
	}
	if err := parentCmd.Start(); err != nil {
		t.Fatalf("parent start failed: %v", err)
	}

	sc := bufio.NewScanner(stdout)
	var line string
	for sc.Scan() {
		txt := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(txt, "PIDS:") {
			line = txt
			break
		}
	}
	if line == "" {
		_ = parentCmd.Process.Kill()
		t.Fatalf("failed to read PIDS line from parent_with_detached")
	}
	parts := strings.Split(strings.TrimPrefix(line, "PIDS:"), ":")
	if len(parts) != 2 {
		_ = parentCmd.Process.Kill()
		t.Fatalf("unexpected PIDs output: %q", line)
	}
	normalChildPid, _ := strconv.Atoi(parts[0])
	detachedChildPid, _ := strconv.Atoi(parts[1])

	defer func() {
		if p, err := os.FindProcess(detachedChildPid); err == nil {
			_ = p.Kill()
		}
		if parentCmd.Process != nil {
			_ = parentCmd.Process.Kill()
		}
	}()

	// 부모 서버 프로세스 강제 종료
	_ = parentCmd.Process.Kill()

	// 일반 자식 프로세스는 즉시 회수되어야 함
	if !waitForPidState(normalChildPid, false, 3*time.Second) {
		t.Fatalf("expected normal child (PID %d) to be reaped on parent kill", normalChildPid)
	}

	// DetachFromJob이 적용된 인스톨러/재시작 프로세스는 부모 종료 후에도 살아남아야 함
	time.Sleep(300 * time.Millisecond)
	if !isPidAlive(detachedChildPid) {
		t.Fatalf("expected detached process (PID %d) with DetachFromJob to survive parent termination", detachedChildPid)
	}
}
