//go:build windows

package updater

import (
	"chzzk-dock/internal/core"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	GithubReleasesAPI = "https://api.github.com/repos/MK0522/chzzk-dock/releases/latest"
)

// UpdateInfo: 최신 릴리즈 정보 DTO
type UpdateInfo struct {
	Channel           core.UpdateChannel `json:"update_channel,omitempty"`
	Portable          bool               `json:"portable,omitempty"`
	UnavailableReason string             `json:"unavailable_reason,omitempty"`
	CanForceInstall   bool               `json:"can_force_install,omitempty"`
	replaceCapable    bool               // Derived solely from the release asset; never supplied by the UI.
	HasUpdate         bool               `json:"has_update"`
	ShouldPrompt      bool               `json:"should_prompt"`
	CurrentVersion    string             `json:"current_version"`
	LatestVersion     string             `json:"latest_version"`
	ReleaseTitle      string             `json:"release_title"`
	ReleaseNotes      string             `json:"release_notes"`
	ReleaseURL        string             `json:"release_url"`
	DownloadURL       string             `json:"download_url"`
	AssetSize         int64              `json:"asset_size"`
	AssetDigest       string             `json:"asset_digest,omitempty"`
	AlreadyDownloaded bool               `json:"already_downloaded"`
}

// UpdateProgress: 다운로드 및 실행 진행 상황
type UpdateProgress struct {
	Force    bool   `json:"force"`
	Version  string `json:"target_version"`
	Channel  string `json:"update_channel"`
	Active   bool   `json:"active"`
	Percent  int    `json:"percent"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
	SpeedBps int64  `json:"speed_bps"`
	Done     bool   `json:"done"`
	Error    string `json:"error"`
}

var (
	updateCacheMu   sync.Mutex
	cachedUpdate    *UpdateInfo
	cachedChannel   core.UpdateChannel
	lastCheckTime   time.Time
	progressMu      sync.RWMutex
	currentProgress UpdateProgress
)

// SemVerInfo: 시맨틱 버전 상세 구조체
type SemVerInfo struct {
	Major        int
	Minor        int
	Patch        int
	IsPrerelease bool
	PreWeight    int
	PreNum       int
	PreRaw       string
}

func ParseSemVerInfo(v string) SemVerInfo {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")

	if idx := strings.Index(v, "+"); idx != -1 {
		v = v[:idx]
	}

	var preStr string
	// 하이픈(-) 또는 언더스코어(_)로 사전 릴리즈 분리
	if idx := strings.IndexAny(v, "-_"); idx != -1 {
		preStr = v[idx+1:]
		v = v[:idx]
	}

	parts := strings.Split(v, ".")
	var nums [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil {
			nums[i] = n
		}
	}

	res := SemVerInfo{
		Major: nums[0],
		Minor: nums[1],
		Patch: nums[2],
	}

	preStr = strings.TrimSpace(preStr)
	if preStr == "" {
		return res
	}

	res.IsPrerelease = true
	res.PreRaw = strings.ToLower(preStr)

	// 사전 릴리즈 단계 판별 (alpha < beta < rc)
	switch {
	case strings.Contains(res.PreRaw, "alpha"):
		res.PreWeight = 10
	case strings.Contains(res.PreRaw, "beta"):
		res.PreWeight = 20
	case strings.Contains(res.PreRaw, "rc"):
		res.PreWeight = 30
	default:
		res.PreWeight = 5
	}

	// beta10이 beta2보다 뒤에 오도록 사전 릴리즈 번호를 숫자로 비교한다.
	numStr := strings.TrimLeftFunc(res.PreRaw, func(r rune) bool {
		return r < '0' || r > '9'
	})
	if n, err := strconv.Atoi(numStr); err == nil {
		res.PreNum = n
	}

	return res
}

// CompareSemVer: v1 < v2 (-1), v1 == v2 (0), v1 > v2 (1)
// 숫자 부분이 같으면 정식 버전이 사전 릴리즈보다 우선한다.
func CompareSemVer(v1, v2 string) int {
	sv1 := ParseSemVerInfo(v1)
	sv2 := ParseSemVerInfo(v2)

	if c := slices.Compare([]int{sv1.Major, sv1.Minor, sv1.Patch}, []int{sv2.Major, sv2.Minor, sv2.Patch}); c != 0 {
		return c
	}

	if !sv1.IsPrerelease && sv2.IsPrerelease {
		return 1
	}
	if sv1.IsPrerelease && !sv2.IsPrerelease {
		return -1
	}
	if !sv1.IsPrerelease && !sv2.IsPrerelease {
		return 0
	}

	if c := cmp.Compare(sv1.PreWeight, sv2.PreWeight); c != 0 {
		return c
	}

	if c := cmp.Compare(sv1.PreNum, sv2.PreNum); c != 0 {
		return c
	}

	return strings.Compare(sv1.PreRaw, sv2.PreRaw)
}

func getInstallerTempPath(version string) string {
	cleanVer := strings.TrimPrefix(strings.TrimSpace(version), "v")
	return filepath.Join(os.TempDir(), fmt.Sprintf("chzzk-dock-setup-%s.exe", cleanVer))
}

func (info UpdateInfo) packagePath() string {
	if !info.Portable {
		return getInstallerTempPath(info.LatestVersion)
	}
	version := normalizeReplaceTag(info.LatestVersion)
	return filepath.Join(os.TempDir(), "chzzk-dock-portable-update-"+version+".zip")
}

// Remove old downloads of the current edition only, never files in an installation or Data folder.
func cleanOldUpdatePackages(info UpdateInfo) {
	progressMu.Lock()
	defer progressMu.Unlock()
	if currentProgress.Active {
		return
	}
	tempDir := os.TempDir()
	pattern := "chzzk-dock-setup-*.exe*"
	if info.Portable {
		pattern = "chzzk-dock-portable-update-*.zip*"
	}
	keepName := filepath.Base(info.packagePath())
	if matches, err := filepath.Glob(filepath.Join(tempDir, pattern)); err == nil {
		for _, m := range matches {
			if filepath.Base(m) != keepName {
				verifiedUpdatePackages.Delete(m)
				_ = os.Remove(m)
			}
		}
	}
}

// CleanupLegacyArtifactsIfNeeded: 버전 변경 후 최초 1회 실행 시 구버전 임시 파일 및 레거시 잔재 일괄 청소
func CleanupLegacyArtifactsIfNeeded(currentVersion string) {
	if core.IsPortable() {
		return
	}
	route, err := currentUpdateRoute(false)
	if err == nil && !route.replace {
		cleanupLegacyArtifactsInDir(currentVersion, filepath.Dir(route.target), true)
	}
}

func removeRequiredPath(path string) bool {
	if err := os.RemoveAll(path); err != nil && !os.IsNotExist(err) {
		core.LogWarn("[Cleanup] 필수 잔재 삭제 실패 (다음 실행 시 재시도): %s (%v)", path, err)
		return false
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		core.LogWarn("[Cleanup] 삭제 시도 후에도 경로가 남아 있음 (다음 실행 시 재시도): %s", path)
		return false
	}
	return true
}

func cleanupLegacyArtifactsInDir(currentVersion, exeDir string, registered bool) {
	currentVersion = strings.TrimSpace(currentVersion)
	if currentVersion == "" {
		return
	}
	st := core.LoadSettings()
	if st.LastCleanedVersion == currentVersion {
		return
	}

	allRequiredRemoved := true
	checkRemove := func(path string) {
		if !removeRequiredPath(path) {
			allRequiredRemoved = false
		}
	}

	tempDir := os.TempDir()
	checkRemove(filepath.Join(tempDir, "chzzk_dock_temp_icon.ico"))
	if matches, err := filepath.Glob(filepath.Join(tempDir, "chzzk-dock-setup-*.exe*")); err == nil {
		for _, m := range matches {
			checkRemove(m)
		}
	}

	appData := os.Getenv("LOCALAPPDATA")
	if appData == "" {
		appData = os.Getenv("USERPROFILE")
	}
	if appData != "" {
		// 필수 삭제 대상: 폐기된 테스트 프로필 및 과거 오설치 실행 파일
		checkRemove(filepath.Join(appData, "ChzzkObsDock", "webview_profile_test"))
		checkRemove(filepath.Join(appData, "chzzk-dock.exe"))
		checkRemove(filepath.Join(appData, "CHZZK OBS Dock", "chzzk-dock.exe"))

		// 최선 시도(Best-effort) 대상: 현재 사용 중인 프로필의 WebView2 캐시는 런타임 중 잠길 수 있으므로 완료 판정에서 제외
		_ = os.RemoveAll(filepath.Join(appData, "ChzzkObsDock", "dock_profile", "EBWebView", "Default", "Cache"))
		_ = os.RemoveAll(filepath.Join(appData, "ChzzkObsDock", "dock_profile", "EBWebView", "Default", "Code Cache"))
		_ = os.RemoveAll(filepath.Join(appData, "ChzzkObsDock", "webview_profile", "EBWebView", "Default", "Cache"))
		_ = os.RemoveAll(filepath.Join(appData, "ChzzkObsDock", "webview_profile", "EBWebView", "Default", "Code Cache"))
	}

	// 개발 폴더(예: chzzk-dock)에서 실행된 경우 배포 폴더 정리를 생략하고 완료 마커(LastCleanedVersion)도 갱신하지 않음
	isProdInstallDir := exeDir != "" && strings.EqualFold(filepath.Base(exeDir), "CHZZK OBS Dock")
	if isProdInstallDir {
		checkRemove(filepath.Join(exeDir, "ui"))
		checkRemove(filepath.Join(exeDir, "chzzk_dock_launcher.lua"))
		checkRemove(filepath.Join(exeDir, "chzzk-obs-dock.exe"))
	} else if !registered {
		return
	}

	if !allRequiredRemoved {
		return
	}

	if _, err := core.UpdateSettings(func(s *core.AppSettings) error { s.LastCleanedVersion = currentVersion; return nil }); err == nil {
		core.LogInfo("[Cleanup] 버전(%s) 마이그레이션 및 레거시 잔재 1회 정리 완료", currentVersion)
	}
}

func normalizeSHA256Hex(digest string) string {
	d := strings.ToLower(strings.TrimSpace(digest))
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(d); err != nil {
		return ""
	}
	return d
}

func verifyFileSHA256(filePath, expectedDigest string) bool {
	expectedHex := normalizeSHA256Hex(expectedDigest)
	if expectedHex == "" {
		return false
	}
	f, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer f.Close()

	actualHex, err := fileSHA256(f)
	return err == nil && actualHex == expectedHex
}

func fileSHA256(f *os.File) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// CheckForUpdate: GitHub Releases API 비동기 조회 (10분 캐시)
func CheckForUpdate(currentVersion string, force bool) (*UpdateInfo, error) {
	settings := core.LoadSettings()
	if !force && !settings.IsAutoCheckUpdate() {
		return &UpdateInfo{CurrentVersion: currentVersion, LatestVersion: currentVersion, Portable: core.IsPortable()}, nil
	}
	info, err := lookupUpdate(currentVersion, settings.GetUpdateChannel(), force)
	if err != nil {
		return nil, err
	}
	if !info.HasUpdate {
		return &info, nil
	}
	info.ShouldPrompt = settings.GetSkipUpdateVersion() != info.LatestVersion
	info.AlreadyDownloaded = isUpdatePackageRecorded(info)
	return availableUpdate(info, currentUpdateRoute), nil
}

// Recheck local eligibility even for cached releases. Never mutate the shared cache.
func availableUpdate(info UpdateInfo, route func(bool) (updateRoute, error)) *UpdateInfo {
	if info.UnavailableReason != "" {
		// A release without the correct edition simply has no installable update.
		info.HasUpdate, info.ShouldPrompt = false, false
		return &info
	}
	if info.DownloadURL == "" || normalizeSHA256Hex(info.AssetDigest) == "" {
		info.UnavailableReason = "설치 파일이나 검증 정보를 확인할 수 없습니다. 나중에 다시 확인해 주세요."
	} else if _, err := route(info.replaceCapable); err != nil {
		info.UnavailableReason = err.Error()
		if !info.Portable {
			info.CanForceInstall = true
		}
	}
	if info.UnavailableReason != "" {
		info.HasUpdate, info.ShouldPrompt = false, false
	}
	return &info
}

func lookupUpdate(currentVersion string, channel core.UpdateChannel, force bool) (UpdateInfo, error) {
	portable := core.IsPortable()
	updateCacheMu.Lock()
	if !force && cachedUpdate != nil && cachedUpdate.Portable == portable && cachedChannel == channel && cachedUpdate.CurrentVersion == currentVersion && time.Since(lastCheckTime) < 10*time.Minute {
		info := *cachedUpdate
		updateCacheMu.Unlock()
		return info, nil
	}
	updateCacheMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: validateUpdaterRedirect}
	targetRelease, err := fetchUpdateRelease(ctx, client, GithubReleasesAPI, channel)
	if err != nil {
		return UpdateInfo{}, err
	}
	if targetRelease.TagName == "" {
		updateCacheMu.Lock()
		cachedUpdate = nil
		updateCacheMu.Unlock()
		return UpdateInfo{CurrentVersion: currentVersion, LatestVersion: currentVersion, Portable: core.IsPortable()}, nil
	}
	latestVer := targetRelease.TagName
	var asset setupAsset
	var assetErr error
	if portable {
		asset, assetErr = selectPortableUpdateAsset(targetRelease.Assets, latestVer)
	} else {
		asset, _ = selectNamedUpdateAsset(targetRelease.Assets, setupAssetName)
	}
	info := UpdateInfo{
		Portable:       portable,
		Channel:        channel,
		replaceCapable: !portable && asset.supportsReplacement(latestVer),
		HasUpdate:      CompareSemVer(currentVersion, latestVer) < 0,
		CurrentVersion: currentVersion,
		LatestVersion:  latestVer,
		ReleaseTitle:   targetRelease.Name,
		ReleaseNotes:   targetRelease.Body,
		ReleaseURL:     targetRelease.HTMLURL,
		DownloadURL:    asset.URL,
		AssetSize:      asset.Size,
		AssetDigest:    asset.Digest,
	}
	if info.HasUpdate && assetErr != nil {
		info.UnavailableReason = assetErr.Error()
	}

	updateCacheMu.Lock()
	cachedUpdate = &info
	cachedChannel = channel
	lastCheckTime = time.Now()
	updateCacheMu.Unlock()
	cleanOldUpdatePackages(info)

	return info, nil
}

// Stores verified downloads by path for the lifetime of the app.
var verifiedUpdatePackages sync.Map

func isUpdatePackageRecorded(update UpdateInfo) bool {
	digest := normalizeSHA256Hex(update.AssetDigest)
	if update.LatestVersion == "" || digest == "" {
		return false
	}
	path := update.packagePath()
	if recorded, ok := verifiedUpdatePackages.Load(path); !ok || recorded != digest {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && (!update.Portable || info.Size() == update.AssetSize)
}

func isUpdatePackageReady(update UpdateInfo) bool {
	digest := normalizeSHA256Hex(update.AssetDigest)
	if update.LatestVersion == "" || digest == "" {
		return false
	}
	path := update.packagePath()
	stat, err := os.Stat(path)
	if err != nil || !stat.Mode().IsRegular() {
		return false
	}
	if (update.Portable && stat.Size() != update.AssetSize) || !verifyFileSHA256(path, digest) {
		verifiedUpdatePackages.Delete(path)
		_ = os.Remove(path)
		return false
	}
	verifiedUpdatePackages.Store(path, digest)
	return true
}

func (p *UpdateProgress) setDownload(received, total int64, percent int, speed int64) {
	p.Active, p.Received, p.Total, p.Percent, p.SpeedBps = true, received, total, percent, speed
}

func GetUpdateProgress() UpdateProgress {
	progressMu.RLock()
	defer progressMu.RUnlock()
	return currentProgress
}

// ExecuteUpdate downloads the approved update and applies it for the running edition.
func ExecuteUpdate(info UpdateInfo, onShutdown func()) error {
	if info.Portable != core.IsPortable() {
		return fmt.Errorf("현재 앱 유형의 업데이트가 아닙니다")
	}
	return executeUpdate(info, onShutdown, currentUpdateRoute)
}

// ExecuteForceInstall downloads and SHA256-verifies the official installer, then opens it
// normally without automatic route detection or in-place replacement flags.
func ExecuteForceInstall(info UpdateInfo) error {
	if info.Portable || core.IsPortable() {
		return fmt.Errorf("포터블 버전은 일반 설치 창으로 열 수 없습니다.")
	}
	return executeUpdate(info, nil, func(bool) (updateRoute, error) {
		return updateRoute{force: true}, nil
	})
}

func executeUpdate(info UpdateInfo, onShutdown func(), route func(bool) (updateRoute, error)) error {
	version := info.LatestVersion
	if !info.Channel.Valid() || info.Channel != core.LoadSettings().GetUpdateChannel() || !info.Channel.Allows(version, strings.Contains(version, "-")) {
		return fmt.Errorf("선택한 채널의 업데이트가 아닙니다")
	}
	chosen, err := route(info.replaceCapable)
	if err != nil {
		return err
	}
	if chosen.portable != info.Portable {
		return errUpdateLocation
	}
	if info.Portable && !portableAssetMatchesTag(setupAsset{
		Name: portableUpdateAssetName, URL: info.DownloadURL, Size: info.AssetSize, Digest: info.AssetDigest,
	}, version) {
		return fmt.Errorf("릴리스의 포터블 ZIP 정보가 올바르지 않습니다.")
	}
	if (chosen.replace || chosen.portable) && onShutdown == nil {
		return errReplaceNoShutdown
	}
	if info.CurrentVersion != "" && CompareSemVer(info.CurrentVersion, version) >= 0 {
		return fmt.Errorf("현재보다 새 버전만 설치할 수 있습니다")
	}
	info.AssetDigest = normalizeSHA256Hex(info.AssetDigest)
	if info.AssetDigest == "" {
		return fmt.Errorf("릴리즈 해시(SHA-256) 검증 정보가 없어 업데이트를 진행할 수 없습니다")
	}
	progressMu.Lock()
	if currentProgress.Active {
		progressMu.Unlock()
		return fmt.Errorf("이미 업데이트 다운로드가 진행 중입니다")
	}
	currentProgress = UpdateProgress{Active: true, Total: info.AssetSize, Force: chosen.force, Version: version, Channel: string(info.Channel)}
	progressMu.Unlock()

	path := info.packagePath()
	ready := isUpdatePackageReady(info)
	if !ready && info.DownloadURL == "" {
		return failUpdate(fmt.Errorf("다운로드 URL이 비어 있습니다"))
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				failUpdate(fmt.Errorf("패닉 발생: %v", r))
			}
		}()

		if ready {
			core.LogInfo("[Updater] 기존에 다운로드 완료된 업데이트 파일 사용: %s", path)
			progressMu.Lock()
			currentProgress.Received = info.AssetSize
			currentProgress.Percent = 100
			progressMu.Unlock()
		} else if err := downloadUpdatePackage(info, path); err != nil {
			failUpdate(err)
			return
		}

		apply := launchUpdateSetup
		if chosen.portable {
			apply = launchPortableUpdate
		}
		if err := apply(path, info, chosen, route); err != nil {
			verifiedUpdatePackages.Delete(path)
			failUpdate(fmt.Errorf("업데이트 적용 실패: %w", err))
			return
		}

		progressMu.Lock()
		currentProgress.Done = true
		currentProgress.Active = false
		progressMu.Unlock()

		if chosen.force {
			core.LogInfo("[Updater] 일반 설치 창을 열었습니다.")
			return
		}
		core.LogInfo("[Updater] 업데이트가 준비됐습니다. 현재 프로세스 종료 준비...")
		if onShutdown != nil {
			onShutdown()
		}
		os.Exit(0)
	}()
	return nil
}

func failUpdate(err error) error {
	progressMu.Lock()
	currentProgress.Active = false
	currentProgress.Done = false
	currentProgress.Error = err.Error()
	progressMu.Unlock()
	core.LogError("[Updater] %v", err)
	return err
}

const maxSetupArchiveBytes int64 = 128 << 20

func isAllowedUpdaterRedirectHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	switch h {
	case "github.com", "api.github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		return true
	}
	if strings.HasSuffix(h, ".githubusercontent.com") {
		sub := strings.TrimSuffix(h, ".githubusercontent.com")
		return sub != "" && !strings.HasPrefix(sub, ".") && !strings.HasSuffix(sub, ".") && !strings.Contains(sub, "..")
	}
	return false
}

func validateUpdaterRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return fmt.Errorf("업데이트 리다이렉트 횟수 제한(10회)을 초과했습니다.")
	}
	if req.URL == nil || !strings.EqualFold(req.URL.Scheme, "https") || req.URL.User != nil {
		return fmt.Errorf("허용되지 않은 업데이트 리다이렉트 스킴 또는 URL입니다.")
	}
	if !isAllowedUpdaterRedirectHost(req.URL.Hostname()) {
		return fmt.Errorf("허용되지 않은 업데이트 리다이렉트 호스트입니다: %s", req.URL.Hostname())
	}
	return nil
}

func downloadUpdatePackage(info UpdateInfo, path string) error {
	client := &http.Client{Timeout: 10 * time.Minute, CheckRedirect: validateUpdaterRedirect}
	const maxAttempts = 3 // 최초 1회 + 최대 2회 재다운로드 시도
	var err error
	for attempt := range maxAttempts {
		if attempt > 0 {
			progressMu.Lock()
			currentProgress.setDownload(0, info.AssetSize, 0, 0)
			progressMu.Unlock()
			time.Sleep(time.Second)
		}
		if err = downloadUpdatePackageOnce(client, info, path); err == nil {
			verifiedUpdatePackages.Store(path, info.AssetDigest)
			return nil
		}
		core.LogWarn("[Updater] 시도 %d/%d 오류: %v", attempt+1, maxAttempts, err)
	}
	return fmt.Errorf("%w (재다운로드 %d회 시도 후 실패)", err, maxAttempts-1)
}

func downloadUpdatePackageOnce(client *http.Client, info UpdateInfo, path string) error {
	resp, err := client.Get(info.DownloadURL)
	if err != nil {
		return fmt.Errorf("다운로드 실패: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("다운로드 서버 응답 오류 (HTTP %d)", resp.StatusCode)
	}

	var body io.Reader = resp.Body
	if info.Portable {
		if !validPortablePackageSize(info.AssetSize) || (resp.ContentLength >= 0 && resp.ContentLength != info.AssetSize) {
			return fmt.Errorf("포터블 ZIP 크기가 릴리스 정보와 일치하지 않습니다.")
		}
		// Count at most one extra byte even if the server streams without a length.
		body = io.LimitReader(body, info.AssetSize+1)
	} else {
		if info.AssetSize > maxSetupArchiveBytes || resp.ContentLength > maxSetupArchiveBytes {
			return fmt.Errorf("업데이트 설치 파일 크기가 허용 한도를 초과했습니다.")
		}
		if info.AssetSize > 0 {
			if resp.ContentLength >= 0 && resp.ContentLength != info.AssetSize {
				return fmt.Errorf("업데이트 설치 파일 크기가 릴리스 정보와 일치하지 않습니다.")
			}
			body = io.LimitReader(body, info.AssetSize+1)
		} else {
			body = io.LimitReader(body, maxSetupArchiveBytes+1)
		}
	}
	out, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("임시 파일 생성 실패: %w", err)
	}
	tmp := out.Name()
	defer func() {
		if tmp != "" {
			_ = os.Remove(tmp)
		}
	}()
	total := resp.ContentLength
	if total <= 0 {
		total = info.AssetSize
	}
	start := time.Now()
	meter := downloadMeter{total: total, lastTick: start}
	hash := sha256.New()
	received, copyErr := io.Copy(io.MultiWriter(out, hash, &meter), body)
	closeErr := out.Close()
	if copyErr != nil {
		return fmt.Errorf("데이터 수신 또는 쓰기 실패: %w", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("파일 저장 실패: %w", closeErr)
	}
	if info.Portable && received != info.AssetSize {
		return fmt.Errorf("포터블 ZIP 크기가 릴리스 정보와 일치하지 않습니다.")
	}
	if !info.Portable {
		if received > maxSetupArchiveBytes {
			return fmt.Errorf("업데이트 설치 파일 크기가 허용 한도를 초과했습니다.")
		}
		if info.AssetSize > 0 && received != info.AssetSize {
			return fmt.Errorf("업데이트 설치 파일 크기가 릴리스 정보와 일치하지 않습니다.")
		}
	}
	if hex.EncodeToString(hash.Sum(nil)) != info.AssetDigest {
		return fmt.Errorf("다운로드된 업데이트 파일의 무결성(SHA-256 해시) 검증에 실패했습니다.")
	}

	// 해시 검증이 완료된 업데이트 파일을 확정
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("업데이트 파일 확정 실패: %w", err)
	}
	tmp = ""
	progressMu.Lock()
	currentProgress.setDownload(received, received, 100, 0)
	progressMu.Unlock()
	core.LogInfo("[Updater] 업데이트 다운로드 및 해시 검증 완료 (%d bytes) -> %s (경과: %v)", received, path, time.Since(start).Round(time.Millisecond))
	return nil
}

type downloadMeter struct {
	total, received, lastReceived int64
	lastTick                      time.Time
}

func (m *downloadMeter) Write(p []byte) (int, error) {
	m.received += int64(len(p))
	now := time.Now()
	elapsed := now.Sub(m.lastTick)
	if elapsed >= 150*time.Millisecond {
		percent := 0
		if m.total > 0 {
			percent = min(99, int(100*float64(m.received)/float64(m.total)))
		}
		speed := int64(float64(m.received-m.lastReceived) / elapsed.Seconds())
		progressMu.Lock()
		currentProgress.setDownload(m.received, m.total, percent, speed)
		progressMu.Unlock()
		m.lastTick, m.lastReceived = now, m.received
	}
	return len(p), nil
}
