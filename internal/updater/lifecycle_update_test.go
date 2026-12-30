//go:build windows

package updater

import (
	"chzzk-dock/internal/core"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestVerifyFileSHA256AndReady(t *testing.T) {
	version := "v9.9.9-test"
	installerPath := getInstallerTempPath(version)
	defer os.Remove(installerPath)

	validPayload := []byte("mock-installer-binary-content-for-sha256-test")
	sum := sha256.Sum256(validPayload)
	validDigest := "sha256:" + hex.EncodeToString(sum[:])

	if err := os.WriteFile(installerPath, validPayload, 0644); err != nil {
		t.Fatalf("failed to write test installer: %v", err)
	}

	// 1. 정상 해시 일치 시 true 반환 및 파일 유지
	if !verifyFileSHA256(installerPath, validDigest) {
		t.Fatalf("expected verifyFileSHA256 to succeed with valid digest")
	}
	if !isUpdatePackageReady(UpdateInfo{LatestVersion: version, AssetDigest: validDigest}) {
		t.Fatalf("expected isUpdatePackageReady to return true for valid file")
	}
	if _, err := os.Stat(installerPath); err != nil {
		t.Fatalf("expected valid installer file to remain on disk: %v", err)
	}

	// 2. 1바이트 변조 시 false 반환 및 손상된 파일 즉시 삭제 확인
	corruptedPayload := append([]byte(nil), validPayload...)
	corruptedPayload[0] ^= 0xFF
	if err := os.WriteFile(installerPath, corruptedPayload, 0644); err != nil {
		t.Fatalf("failed to write corrupted installer: %v", err)
	}

	if isUpdatePackageReady(UpdateInfo{LatestVersion: version, AssetDigest: validDigest}) {
		t.Fatalf("expected isUpdatePackageReady to return false for corrupted file")
	}
	if _, err := os.Stat(installerPath); !os.IsNotExist(err) {
		t.Fatalf("expected corrupted installer file to be automatically removed, got err: %v", err)
	}
}

func TestExecuteUpdateRetryFailureAfterTwoRetries(t *testing.T) {
	tmpAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmpAppData)
	core.InvalidateSettingsCache()

	betaTrue := true
	_ = core.SaveSettings(core.AppSettings{
		EnableBetaUpdates: &betaTrue,
		HttpPort:          8081,
	})

	version := "v9.9.8-beta77"
	installerPath := getInstallerTempPath(version)
	tmpInstallerPath := installerPath + ".tmp"
	defer os.Remove(installerPath)
	defer os.Remove(tmpInstallerPath)

	expectedPayload := []byte("expected-authentic-installer-payload")
	sum := sha256.Sum256(expectedPayload)
	expectedDigest := "sha256:" + hex.EncodeToString(sum[:])

	var requestCount atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("corrupted-payload-from-server"))
	}))
	defer ts.Close()

	var shutdownCalled atomic.Bool
	err := executeUpdate(UpdateInfo{Channel: core.UpdateChannelPreview, LatestVersion: version, DownloadURL: ts.URL, AssetSize: int64(len(expectedPayload)), AssetDigest: expectedDigest}, func() {
		shutdownCalled.Store(true)
	}, mockRegisteredRoute)
	if err != nil {
		t.Fatalf("ExecuteUpdate initial call returned unexpected error: %v", err)
	}

	deadline := time.Now().Add(8 * time.Second)
	var finalProgress UpdateProgress
	for time.Now().Before(deadline) {
		finalProgress = GetUpdateProgress()
		if !finalProgress.Active {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	if finalProgress.Active {
		t.Fatalf("expected update progress to become inactive after retries exhausted")
	}
	if got := requestCount.Load(); got != 3 {
		t.Fatalf("expected exactly 3 download attempts (1 initial + 2 retries), got %d", got)
	}
	if !strings.Contains(finalProgress.Error, "재다운로드 2회 시도 후 실패") {
		t.Fatalf("expected error message to mention 2 retries failure, got: %q", finalProgress.Error)
	}
	if shutdownCalled.Load() {
		t.Fatalf("expected onShutdown NOT to be called when verification fails")
	}
	if _, err := os.Stat(installerPath); !os.IsNotExist(err) {
		t.Fatalf("expected no final installer file on disk after hash failure")
	}
	if _, err := os.Stat(tmpInstallerPath); !os.IsNotExist(err) {
		t.Fatalf("expected temporary installer file (.tmp) to be cleaned up")
	}
}

func TestLegacyCleanupDirectoryGuard(t *testing.T) {
	tmpAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmpAppData)
	core.InvalidateSettingsCache()

	_ = core.SaveSettings(core.AppSettings{
		HttpPort: 8081,
		BroadcastPresets: []core.BroadcastPreset{
			{ID: "p1", Name: "테스트프리셋", Title: "방송제목"},
		},
	})

	// 1. 개발 폴더명("chzzk-dock")에서 v0.6.3-rc1 실행 시:
	//    ui/ 폴더가 보존되어야 하며, LastCleanedVersion 마커도 갱신되지 않아야 함
	devRoot := filepath.Join(t.TempDir(), "chzzk-dock")
	devUIDir := filepath.Join(devRoot, "ui", "main-dock")
	if err := os.MkdirAll(devUIDir, 0755); err != nil {
		t.Fatalf("failed to create dev ui dir: %v", err)
	}
	devDummyFile := filepath.Join(devUIDir, "index.html")
	_ = os.WriteFile(devDummyFile, []byte("<html></html>"), 0644)

	cleanupLegacyArtifactsInDir("v0.6.3-rc1", devRoot, false)

	if _, err := os.Stat(devDummyFile); err != nil {
		t.Fatalf("expected dev directory ui/index.html to be preserved, but got error: %v", err)
	}
	if gotVer := core.LoadSettings().LastCleanedVersion; gotVer != "" {
		t.Fatalf("expected LastCleanedVersion NOT to be updated when run from dev directory, got %q", gotVer)
	}

	cleanupLegacyArtifactsInDir("v0.6.2", devRoot, true)
	if core.LoadSettings().LastCleanedVersion != "v0.6.2" {
		t.Fatal("custom installation cleanup did not finish")
	}
	if _, err := os.Stat(devDummyFile); err != nil {
		t.Fatal("custom installation lost unrelated files")
	}

	// 2. 동일한 버전("v0.6.3-rc1")으로 실제 배포 폴더명("CHZZK OBS Dock")에서 실행 시:
	//    생략되지 않고 레거시 ui/, 구 exe, 구 lua 삭제 및 LastCleanedVersion 기록 확인
	prodRoot := filepath.Join(t.TempDir(), "CHZZK OBS Dock")
	prodUIDir := filepath.Join(prodRoot, "ui")
	_ = os.MkdirAll(prodUIDir, 0755)
	_ = os.WriteFile(filepath.Join(prodUIDir, "old.html"), []byte("old"), 0644)
	_ = os.WriteFile(filepath.Join(prodRoot, "chzzk_dock_launcher.lua"), []byte("old-lua"), 0644)
	_ = os.WriteFile(filepath.Join(prodRoot, "chzzk-obs-dock.exe"), []byte("old-exe"), 0644)

	cleanupLegacyArtifactsInDir("v0.6.3-rc1", prodRoot, false)
	if _, err := os.Stat(prodUIDir); !os.IsNotExist(err) {
		t.Fatalf("expected legacy ui directory in 'CHZZK OBS Dock' to be removed on same version after dev run")
	}
	if _, err := os.Stat(filepath.Join(prodRoot, "chzzk_dock_launcher.lua")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy chzzk_dock_launcher.lua in 'CHZZK OBS Dock' to be removed")
	}
	if _, err := os.Stat(filepath.Join(prodRoot, "chzzk-obs-dock.exe")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy chzzk-obs-dock.exe in 'CHZZK OBS Dock' to be removed")
	}

	stAfter := core.LoadSettings()
	if stAfter.LastCleanedVersion != "v0.6.3-rc1" {
		t.Fatalf("expected LastCleanedVersion=v0.6.3-rc1 after prod cleanup, got %q", stAfter.LastCleanedVersion)
	}
	if len(stAfter.BroadcastPresets) != 1 || stAfter.BroadcastPresets[0].Name != "테스트프리셋" {
		t.Fatalf("expected user BroadcastPresets in settings.json to be intact")
	}
}

// openExclusiveLockFile: Windows에서 삭제가 불가능하도록 공유 모드 0(독점 잠금)으로 파일 핸들을 엽니다.
func openExclusiveLockFile(t *testing.T, path string) syscall.Handle {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	if err := os.WriteFile(path, []byte("locked-content"), 0644); err != nil {
		t.Fatalf("write failed: %v", err)
	}
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatalf("utf16 failed: %v", err)
	}
	h, err := syscall.CreateFile(
		pathPtr,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0, // dwShareMode = 0 (삭제 및 타 프로세스 접근 차단)
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		t.Fatalf("CreateFile exclusive lock failed: %v", err)
	}
	return h
}

func TestLegacyCleanupRetryOnFailureAndCacheExclusion(t *testing.T) {
	tmpAppData := t.TempDir()
	t.Setenv("LOCALAPPDATA", tmpAppData)
	core.InvalidateSettingsCache()

	_ = core.SaveSettings(core.AppSettings{HttpPort: 8081})

	prodRoot := filepath.Join(t.TempDir(), "CHZZK OBS Dock")
	lockedLegacyExe := filepath.Join(prodRoot, "chzzk-obs-dock.exe")

	// 1. 필수 삭제 대상(chzzk-obs-dock.exe)이 잠겨 있어 삭제 실패하는 상황 연출
	hLockedReq := openExclusiveLockFile(t, lockedLegacyExe)
	cleanupLegacyArtifactsInDir("v0.6.3-rc2", prodRoot, false)

	// 필수 대상 삭제에 실패했으므로 LastCleanedVersion이 기록되지 않아야 함
	if got := core.LoadSettings().LastCleanedVersion; got != "" {
		_ = syscall.CloseHandle(hLockedReq)
		t.Fatalf("expected LastCleanedVersion to remain empty when required deletion fails, got %q", got)
	}

	// 2. 필수 삭제 대상의 잠금은 해제하고, 현재 사용 중인 WebView2 캐시(dock_profile/.../Cache)는 잠금 유지
	_ = syscall.CloseHandle(hLockedReq)

	activeCacheFile := filepath.Join(tmpAppData, "ChzzkObsDock", "dock_profile", "EBWebView", "Default", "Cache", "data_0")
	hLockedCache := openExclusiveLockFile(t, activeCacheFile)
	defer syscall.CloseHandle(hLockedCache)

	// 재시도 호출: 필수 삭제 대상은 삭제 성공하고, 활성 캐시 잠금 실패는 완료 판정에서 제외되어야 함
	cleanupLegacyArtifactsInDir("v0.6.3-rc2", prodRoot, false)

	if _, err := os.Stat(lockedLegacyExe); !os.IsNotExist(err) {
		t.Fatalf("expected required legacy exe to be removed on retry")
	}
	if got := core.LoadSettings().LastCleanedVersion; got != "v0.6.3-rc2" {
		t.Fatalf("expected LastCleanedVersion to be updated to v0.6.3-rc2 even when active WebView cache is in use, got %q", got)
	}
}

// isPidAlive: 특정 PID 프로세스가 아직 살아있는지(종료 코드 STILL_ACTIVE = 259) 확인

func TestSwitchingUpdateChannelDoesNotDowngrade(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if _, err := core.UpdateSettings(func(s *core.AppSettings) error {
		s.SetUpdateChannel(core.UpdateChannelRC)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ wanted, errorText string }{
		{"v2.0.0-beta1", "선택한 채널"},
		{"v0.8.3-rc1", "현재보다 새 버전"},
	} {
		info := UpdateInfo{Channel: core.UpdateChannelRC, CurrentVersion: "v0.8.4-beta1", LatestVersion: tc.wanted}
		if err := executeUpdate(info, nil, mockRegisteredRoute); err == nil || !strings.Contains(err.Error(), tc.errorText) {
			t.Fatalf("executeUpdate(%q) = %v, want %q", tc.wanted, err, tc.errorText)
		}
	}
}
