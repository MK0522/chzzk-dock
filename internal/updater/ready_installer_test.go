//go:build windows

package updater

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"chzzk-dock/internal/core"
)

func TestUpdaterLifecycleHelper(t *testing.T) {
	if os.Getenv("CHZZK_TEST_PROCESS_ROLE") != "ready_installer_tester" {
		return
	}
	core.InitProcessJobObject()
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

	err = executeUpdate(UpdateInfo{Channel: core.UpdateChannelStable, LatestVersion: version, AssetSize: int64(len(data)), AssetDigest: digest}, func() {
		fmt.Println("SHUTDOWN_CALLED")
	}, mockRegisteredRoute)
	if err != nil {
		fmt.Printf("EXEC_FAIL:%v\n", err)
		return
	}
	time.Sleep(3 * time.Second)
}

func TestExecuteUpdateReadyInstallerLaunch(t *testing.T) {
	if testing.Short() {
		t.Skip("requires integration environment")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable failed: %v", err)
	}

	cmd := exec.Command(exe, "-test.run=^TestUpdaterLifecycleHelper$")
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
