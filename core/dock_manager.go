//go:build windows

package core

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// AppSettings: 애플리케이션의 비보안/일반 설정 모델
type AppSettings struct {
	SchemaVersion              int                `json:"schema_version,omitempty"`         // 설정 스키마 버전 (기본값: 1)
	WatchdogTimeoutSec         int                `json:"watchdog_timeout_sec"`             // OBS 미감지 시 자체 종료 대기 시간 (초, 0: 즉시 종료, -1: 비활성화)
	WatchdogDisabled           bool               `json:"watchdog_disabled,omitempty"`      // OBS 자동 종료 비활성화 여부
	HttpPort                   int                `json:"http_port"`                        // 기본 HTTP 서버 포트 (기본값: 8081)
	PopupOnStart               *bool              `json:"popup_on_start,omitempty"`         // 프로그램 시작 시 웹뷰 팝업창 자동 열기 (새 설정 기본값: true)
	NotifyOnStartup            *bool              `json:"notify_on_startup,omitempty"`      // 정상 시작 시 Windows 알림 (기본값: true)
	NotifyOnShutdown           *bool              `json:"notify_on_shutdown,omitempty"`     // OBS 종료/미감지로 자동 종료 시 Windows 알림 표시 (기본값: true)
	EnableGPU                  *bool              `json:"enable_gpu,omitempty"`             // 웹뷰 창 GPU 하드웨어 가속 여부 (기본값: true)
	ExternalBrowserGuard       *bool              `json:"external_browser_guard,omitempty"` // 네이버 외 외부 링크 클릭 시 기본 브라우저로 열기 (기본값: true)
	UpdateChannel              UpdateChannel      `json:"update_channel,omitempty"`
	EnableBetaUpdates          *bool              `json:"enable_beta_updates,omitempty"`           // 테스트(Beta) 버전 업데이트 수신 여부 (기본값: false)
	AutoCheckUpdate            *bool              `json:"auto_check_update,omitempty"`             // 앱 시작 시 업데이트 자동 확인 여부 (기본값: true)
	FontScale                  float64            `json:"font_scale"`                              // 독 화면/폰트 배율 (기본값: 1.2)
	ThemeMode                  string             `json:"theme_mode,omitempty"`                    // 화면 테마 ("dark" 기본 / "light")
	RemoteFilterColors         map[string]string  `json:"remote_filter_colors,omitempty"`          // 리모컨 필터 칩 커스텀 포인트 색상 (키: FOLLOW/SUB/DONATION/AD/SHOP)
	RemoteFilterEnabled        map[string]bool    `json:"remote_filter_enabled,omitempty"`         // 리모컨 필터 칩 표시 On/Off 상태 (기본값: 모두 true)
	DismissedWatchPartyNotices map[string]bool    `json:"dismissed_watch_party_notices,omitempty"` // 다시 보지 않음 선택한 같이보기 안내 인덱스 ("0", "1", ...)
	OBSConnectIntroHidden      bool               `json:"obs_connect_intro_hidden,omitempty"`
	DismissedBetaNotices       map[string]bool    `json:"dismissed_beta_notices,omitempty"`      // 다시 보지 않음 선택한 베타 기능 안내 키 ("revenue", "remote", ...)
	CollapsedCategorySections  map[string]bool    `json:"collapsed_category_sections,omitempty"` // 카테고리 드롭다운 접힘 상태 ("favorites", "recommended", "drops")
	OverlaySourceColumns       int                `json:"overlay_source_columns,omitempty"`      // 오버레이 소스 목록 열 배치 (1 또는 2)
	DonationBanner             *bool              `json:"donation_banner,omitempty"`
	RemoteCardPulse            *bool              `json:"remote_card_pulse,omitempty"`
	ShowCategoryStats          bool               `json:"show_category_stats,omitempty"`
	SplitStreamOptions         bool               `json:"split_stream_options,omitempty"`
	DismissedChatHints         map[string]bool    `json:"dismissed_chat_hints,omitempty"`
	ShowViewerCount            *bool              `json:"show_viewer_count,omitempty"`    // 상단 실시간 시청자 수 표시 여부 (기본값: false)
	SkipUpdateVersion          string             `json:"skip_update_version,omitempty"`  // 건너뛴 업데이트 버전 태그
	ObsScriptsDir              string             `json:"obs_scripts_dir,omitempty"`      // 사용자가 지정하거나 마지막으로 설치한 OBS scripts 폴더 경로
	LastCleanedVersion         string             `json:"last_cleaned_version,omitempty"` // 마지막으로 레거시 잔재 청소를 완료한 앱 버전
	BroadcastPresets           []BroadcastPreset  `json:"broadcast_presets,omitempty"`    // 방송 정보 프리셋 목록 (최대 10개)
	CategoryFavorites          []CategoryFavorite `json:"category_favorites,omitempty"`   // 카테고리 즐겨찾기 목록 (최대 8개)
}

// CategoryFavorite: 카테고리 즐겨찾기 데이터 모델
type CategoryFavorite struct {
	CategoryID     string `json:"category_id"`
	CategoryName   string `json:"category_name"`
	CategoryType   string `json:"category_type,omitempty"`
	PosterImageUrl string `json:"poster_image_url,omitempty"`
}

// BroadcastPreset: 방송 정보(제목, 카테고리, 태그) 프리셋 데이터 모델
type BroadcastPreset struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Title        string   `json:"title"`
	CategoryID   string   `json:"category_id"`
	CategoryType string   `json:"category_type,omitempty"`
	CategoryName string   `json:"category_name"`
	Tags         []string `json:"tags"`
}

func (s AppSettings) GetUpdateChannel() UpdateChannel {
	if s.UpdateChannel.Valid() {
		return s.UpdateChannel
	}
	if s.UpdateChannel == "" && s.EnableBetaUpdates != nil && *s.EnableBetaUpdates {
		return UpdateChannelPreview
	}
	return UpdateChannelStable
}
func (s *AppSettings) SetUpdateChannel(channel UpdateChannel) {
	s.UpdateChannel = channel
	legacyPreview := channel == UpdateChannelPreview
	s.EnableBetaUpdates = &legacyPreview
}
func (s *AppSettings) SetEnableBetaUpdates(val bool) {
	if val {
		s.SetUpdateChannel(UpdateChannelPreview)
	} else {
		s.SetUpdateChannel(UpdateChannelStable)
	}
}

func (s AppSettings) IsAutoCheckUpdate() bool {
	if s.AutoCheckUpdate == nil {
		return true // 기본값: 자동 확인 켜짐
	}
	return *s.AutoCheckUpdate
}

func (s *AppSettings) SetAutoCheckUpdate(val bool) {
	s.AutoCheckUpdate = &val
}

func (s AppSettings) IsPopupOnStart() bool {
	return s.PopupOnStart != nil && *s.PopupOnStart
}

func (s *AppSettings) SetPopupOnStart(val bool) {
	s.PopupOnStart = &val
}

func (s AppSettings) IsNotifyOnStartup() bool {
	return s.NotifyOnStartup == nil || *s.NotifyOnStartup
}

func (s *AppSettings) SetNotifyOnStartup(val bool) {
	s.NotifyOnStartup = &val
}

func (s AppSettings) IsNotifyOnShutdown() bool {
	return s.NotifyOnShutdown == nil || *s.NotifyOnShutdown
}

func (s *AppSettings) SetNotifyOnShutdown(val bool) {
	s.NotifyOnShutdown = &val
}

func (s AppSettings) IsEnableGPU() bool {
	return s.EnableGPU == nil || *s.EnableGPU
}

func (s *AppSettings) SetEnableGPU(val bool) {
	s.EnableGPU = &val
}

func (s AppSettings) IsExternalBrowserGuard() bool {
	if s.ExternalBrowserGuard == nil {
		return true // 기본값: 외부 브라우저 가드 활성화
	}
	return *s.ExternalBrowserGuard
}

func (s *AppSettings) SetExternalBrowserGuard(val bool) {
	s.ExternalBrowserGuard = &val
}

func (s *AppSettings) SetFontScale(val float64) {
	if val <= 0 {
		val = 1.2
	} else if val < 0.5 {
		val = 0.5
	} else if val > 4.0 {
		val = 4.0
	}
	s.FontScale = val
}

func (s AppSettings) GetThemeMode() string {
	if s.ThemeMode == "light" {
		return "light"
	}
	return "dark"
}

func (s *AppSettings) SetThemeMode(val string) {
	if val == "light" {
		s.ThemeMode = "light"
	} else {
		s.ThemeMode = "dark"
	}
}

func (s AppSettings) IsShowViewerCount() bool {
	return s.ShowViewerCount != nil && *s.ShowViewerCount
}

func (s *AppSettings) SetShowViewerCount(val bool) {
	s.ShowViewerCount = &val
}

func (s AppSettings) GetSkipUpdateVersion() string {
	return s.SkipUpdateVersion
}

func (s *AppSettings) SetSkipUpdateVersion(val string) {
	s.SkipUpdateVersion = val
}

func GetEnableGPU() bool {
	return LoadSettings().IsEnableGPU()
}

func GetExternalBrowserGuard() bool {
	s := LoadSettings()
	return s.IsExternalBrowserGuard()
}

var (
	shlwapiDLL            = syscall.NewLazyDLL("shlwapi.dll")
	procAssocQueryStringW = shlwapiDLL.NewProc("AssocQueryStringW")
)

const (
	ASSOCSTR_EXECUTABLE = 2
	ASSOCSTR_PROGID     = 20
)

// GetDefaultBrowserName: Windows 공식 Shell API(AssocQueryStringW)를 통해 기본 웹 브라우저 이름을 감지합니다.
func GetDefaultBrowserName() string {
	assocPtr, _ := syscall.UTF16PtrFromString("https")
	extraPtr, _ := syscall.UTF16PtrFromString("open")

	buf := make([]uint16, 512)
	cch := uint32(len(buf))

	// 1차: ASSOCSTR_EXECUTABLE (2)
	ret, _, _ := procAssocQueryStringW.Call(
		0,
		uintptr(ASSOCSTR_EXECUTABLE),
		uintptr(unsafe.Pointer(assocPtr)),
		uintptr(unsafe.Pointer(extraPtr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&cch)),
	)

	var detected string
	if ret == 0 && cch > 0 {
		detected = syscall.UTF16ToString(buf[:cch])
	}

	// 2차: 실패 시 ASSOCSTR_PROGID (20) 조회
	if detected == "" {
		cch = uint32(len(buf))
		ret, _, _ = procAssocQueryStringW.Call(
			0,
			uintptr(ASSOCSTR_PROGID),
			uintptr(unsafe.Pointer(assocPtr)),
			uintptr(unsafe.Pointer(extraPtr)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&cch)),
		)
		if ret == 0 && cch > 0 {
			detected = syscall.UTF16ToString(buf[:cch])
		}
	}

	if detected == "" {
		return "기본 브라우저"
	}

	p := strings.ToLower(detected)
	switch {
	case strings.Contains(p, "whale"):
		return "네이버 웨일(Whale)"
	case strings.Contains(p, "chrome"):
		return "구글 크롬(Chrome)"
	case strings.Contains(p, "msedge") || strings.Contains(p, "edge"):
		return "마이크로소프트 엣지(Edge)"
	case strings.Contains(p, "firefox"):
		return "파이어폭스(Firefox)"
	case strings.Contains(p, "brave"):
		return "브레이브(Brave)"
	case strings.Contains(p, "opera"):
		return "오페라(Opera)"
	default:
		base := filepath.Base(detected)
		if base != "" && base != "." {
			return strings.TrimSuffix(base, filepath.Ext(base))
		}
		return detected
	}
}

// ValidateExternalHTTPURL: 외부 브라우저 실행 대상 URL이 안전한 http(s) URL인지 검증합니다.
func ValidateExternalHTTPURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	return u.String(), true
}

// OpenBrowser: Win32 ShellExecuteW를 통해 기본 웹 브라우저로 대상 URL을 엽니다.
func OpenBrowser(targetURL string) {
	safeURL, ok := ValidateExternalHTTPURL(targetURL)
	if !ok {
		LogWarn("[Security] 허용되지 않은 외부 URL 실행 차단")
		return
	}
	verbPtr, _ := syscall.UTF16PtrFromString("open")
	urlPtr, _ := syscall.UTF16PtrFromString(safeURL)
	procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verbPtr)), uintptr(unsafe.Pointer(urlPtr)), 0, 0, 1 /* SW_SHOWNORMAL */)
}

var (
	settingsMu         sync.Mutex
	cachedSettings     AppSettings
	cachedSettingsPath string
	settingsLoaded     = false
)

func appDataDir() string {
	if IsPortable() {
		return portableDataDir
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if configDir, err := os.UserConfigDir(); err == nil && configDir != "" {
			base = configDir
		} else if home := os.Getenv("USERPROFILE"); home != "" {
			base = home
		} else {
			base = "."
		}
	}
	return filepath.Join(base, "ChzzkObsDock")
}

func getSettingsFilePath() string {
	return filepath.Join(appDataDir(), "settings.json")
}

func normalizeAppSettings(s *AppSettings) {
	if s.WatchdogDisabled || s.WatchdogTimeoutSec < 0 {
		s.WatchdogDisabled = true
		s.WatchdogTimeoutSec = -1
	} else if s.WatchdogTimeoutSec == 0 {
		s.WatchdogDisabled = false
		s.WatchdogTimeoutSec = 0
	}
	if !ValidDockPort(s.HttpPort) {
		s.HttpPort = 8081
	}
}

func defaultAppSettings() AppSettings {
	popup := true
	return AppSettings{WatchdogTimeoutSec: 0, HttpPort: 8081, PopupOnStart: &popup}
}

func readAppSettings(path string) (AppSettings, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return defaultAppSettings(), nil
	}
	if err != nil {
		return AppSettings{}, err
	}
	var s *AppSettings
	if err := json.Unmarshal(data, &s); err != nil {
		return AppSettings{}, err
	}
	if s == nil {
		return AppSettings{}, fmt.Errorf("settings.json: expected an object")
	}
	normalizeAppSettings(s)
	if s.PopupOnStart == nil {
		s.SetPopupOnStart(false)
	}
	if s.FontScale <= 0 {
		s.FontScale = 1.2
	}
	return *s, nil
}

func LoadSettings() AppSettings {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	path := getSettingsFilePath()
	if !settingsLoaded || cachedSettingsPath != path {
		s, err := readAppSettings(path)
		if err != nil {
			s = defaultAppSettings()
		}
		cachedSettings, cachedSettingsPath, settingsLoaded = s, path, true
	}
	return cachedSettings
}

// UpdateSettings serializes load/patch/replace, including other Dock processes.
// A failed read, edit or write leaves the published file and cache untouched.
func UpdateSettings(edit func(*AppSettings) error) (AppSettings, error) {
	return withLockedSettings(func(path string, s AppSettings) (AppSettings, error) {
		if err := edit(&s); err != nil {
			return AppSettings{}, err
		}
		if s.SchemaVersion == 0 {
			s.SchemaVersion = 1
		}
		normalizeAppSettings(&s)
		data, err := json.MarshalIndent(s, "", "  ")
		if err != nil {
			return AppSettings{}, err
		}
		if err = writeFileAtomic(path, data, ".settings-*.tmp"); err != nil {
			return AppSettings{}, err
		}
		cachedSettings, cachedSettingsPath, settingsLoaded = s, path, true
		return s, nil
	})
}

// Serialize the final installer decision with settings writes from all Dock processes.
func withLockedSettings(use func(string, AppSettings) (AppSettings, error)) (AppSettings, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	path := getSettingsFilePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return AppSettings{}, err
	}
	// Lock a stable sibling: the settings file itself is replaced on commit.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return AppSettings{}, err
	}
	defer lock.Close()
	handle := windows.Handle(lock.Fd())
	var ov windows.Overlapped
	if err := windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &ov); err != nil {
		return AppSettings{}, err
	}
	defer windows.UnlockFileEx(handle, 0, 1, 0, &ov)

	s, err := readAppSettings(path)
	if err != nil {
		return AppSettings{}, err
	}
	return use(path, s)
}

func writeFileAtomic(path string, data []byte, pattern string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

// SaveSettings explicitly replaces the whole settings document. Use UpdateSettings
// for all production partial updates so concurrent changes to other fields survive.
func SaveSettings(s AppSettings) error {
	_, err := UpdateSettings(func(dst *AppSettings) error { *dst = s; return nil })
	return err
}

// GetConfiguredPort: 설정된 포트 번호를 반환 (기본값 8081)
func GetConfiguredPort() int {
	return LoadSettings().HttpPort
}

func SaveConfiguredPort(port int) error {
	_, err := UpdateSettings(func(s *AppSettings) error { s.HttpPort = port; return nil })
	return err
}

// GetPopupOnStart: 시작 시 팝업 열기 설정 조회
func GetPopupOnStart() bool {
	return LoadSettings().IsPopupOnStart()
}

// GetNotifyOnShutdown: 자동 종료 시 Windows 알림 표시 여부 조회 (기본값 true)
func GetNotifyOnShutdown() bool {
	return LoadSettings().IsNotifyOnShutdown()
}

func GetBroadcastPresets() []BroadcastPreset {
	st := LoadSettings()
	if st.BroadcastPresets == nil {
		return []BroadcastPreset{}
	}
	return st.BroadcastPresets
}

func SaveBroadcastPresets(presets []BroadcastPreset) error {
	_, err := UpdateSettings(func(s *AppSettings) error { s.BroadcastPresets = presets; return nil })
	return err
}

func GetCategoryFavorites() []CategoryFavorite {
	st := LoadSettings()
	if st.CategoryFavorites == nil {
		return []CategoryFavorite{}
	}
	return st.CategoryFavorites
}

func SaveCategoryFavorites(favs []CategoryFavorite) error {
	if len(favs) > 8 {
		favs = favs[:8]
	}
	_, err := UpdateSettings(func(s *AppSettings) error { s.CategoryFavorites = favs; return nil })
	return err
}

var (
	GithubReleasesAPI = "https://api.github.com/repos/MK0522/chzzk-dock/releases/latest"
)

// UpdateInfo: 최신 릴리즈 정보 DTO
type UpdateInfo struct {
	Channel           UpdateChannel `json:"update_channel,omitempty"`
	Portable          bool          `json:"portable,omitempty"`
	UnavailableReason string        `json:"unavailable_reason,omitempty"`
	replaceCapable    bool          // Derived solely from the release asset; never supplied by the UI.
	HasUpdate         bool          `json:"has_update"`
	ShouldPrompt      bool          `json:"should_prompt"`
	CurrentVersion    string        `json:"current_version"`
	LatestVersion     string        `json:"latest_version"`
	ReleaseTitle      string        `json:"release_title"`
	ReleaseNotes      string        `json:"release_notes"`
	ReleaseURL        string        `json:"release_url"`
	DownloadURL       string        `json:"download_url"`
	AssetSize         int64         `json:"asset_size"`
	AssetDigest       string        `json:"asset_digest,omitempty"`
	AlreadyDownloaded bool          `json:"already_downloaded"`
}

// UpdateProgress: 다운로드 및 실행 진행 상황
type UpdateProgress struct {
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
	cachedChannel   UpdateChannel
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
	if IsPortable() {
		return
	}
	route, err := currentUpdateRoute(false)
	if err == nil && !route.replace {
		cleanupLegacyArtifactsInDir(currentVersion, filepath.Dir(route.target))
	}
}

func removeRequiredPath(path string) bool {
	if err := os.RemoveAll(path); err != nil && !os.IsNotExist(err) {
		LogWarn("[Cleanup] 필수 잔재 삭제 실패 (다음 실행 시 재시도): %s (%v)", path, err)
		return false
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		LogWarn("[Cleanup] 삭제 시도 후에도 경로가 남아 있음 (다음 실행 시 재시도): %s", path)
		return false
	}
	return true
}

func cleanupLegacyArtifactsInDir(currentVersion string, exeDir string) {
	currentVersion = strings.TrimSpace(currentVersion)
	if currentVersion == "" {
		return
	}
	st := LoadSettings()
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
	if !isProdInstallDir {
		return
	}

	checkRemove(filepath.Join(exeDir, "ui"))
	checkRemove(filepath.Join(exeDir, "chzzk_dock_launcher.lua"))
	checkRemove(filepath.Join(exeDir, "chzzk-obs-dock.exe"))

	if !allRequiredRemoved {
		return
	}

	if _, err := UpdateSettings(func(s *AppSettings) error { s.LastCleanedVersion = currentVersion; return nil }); err == nil {
		LogInfo("[Cleanup] 버전(%s) 마이그레이션 및 레거시 잔재 1회 정리 완료", currentVersion)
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
	settings := LoadSettings()
	if !force && !settings.IsAutoCheckUpdate() {
		return &UpdateInfo{CurrentVersion: currentVersion, LatestVersion: currentVersion, Portable: IsPortable()}, nil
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
	}
	if info.UnavailableReason != "" {
		info.HasUpdate, info.ShouldPrompt = false, false
	}
	return &info
}

func lookupUpdate(currentVersion string, channel UpdateChannel, force bool) (UpdateInfo, error) {
	portable := IsPortable()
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
		return UpdateInfo{CurrentVersion: currentVersion, LatestVersion: currentVersion, Portable: IsPortable()}, nil
	}
	latestVer := targetRelease.TagName
	var asset setupAsset
	var assetErr error
	if portable {
		asset, assetErr = selectPortableUpdateAsset(targetRelease.Assets, latestVer)
	} else {
		asset, _ = selectSetupAsset(targetRelease.Assets)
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

func GetUpdateProgress() UpdateProgress {
	progressMu.RLock()
	defer progressMu.RUnlock()
	return currentProgress
}

// ExecuteUpdate downloads the approved update and applies it for the running edition.
func ExecuteUpdate(info UpdateInfo, onShutdown func()) error {
	if info.Portable != IsPortable() {
		return fmt.Errorf("현재 앱 유형의 업데이트가 아닙니다")
	}
	return executeUpdate(info, onShutdown, currentUpdateRoute)
}

func executeUpdate(info UpdateInfo, onShutdown func(), route func(bool) (updateRoute, error)) error {
	version := info.LatestVersion
	if !info.Channel.Valid() || info.Channel != LoadSettings().GetUpdateChannel() || !info.Channel.Allows(version, strings.Contains(version, "-")) {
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
	currentProgress = UpdateProgress{Active: true, Total: info.AssetSize}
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
			LogInfo("[Updater] 기존에 다운로드 완료된 업데이트 파일 사용: %s", path)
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

		LogInfo("[Updater] 업데이트가 준비됐습니다. 현재 프로세스 종료 준비...")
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
	LogError("[Updater] %v", err)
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
			currentProgress = UpdateProgress{Active: true, Total: info.AssetSize}
			progressMu.Unlock()
			time.Sleep(time.Second)
		}
		if err = downloadUpdatePackageOnce(client, info, path); err == nil {
			verifiedUpdatePackages.Store(path, info.AssetDigest)
			return nil
		}
		LogWarn("[Updater] 시도 %d/%d 오류: %v", attempt+1, maxAttempts, err)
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
	currentProgress = UpdateProgress{Active: true, Percent: 100, Received: received, Total: received}
	progressMu.Unlock()
	LogInfo("[Updater] 업데이트 다운로드 및 해시 검증 완료 (%d bytes) -> %s (경과: %v)", received, path, time.Since(start).Round(time.Millisecond))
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
		currentProgress = UpdateProgress{Active: true, Received: m.received, Total: m.total, Percent: percent, SpeedBps: speed}
		progressMu.Unlock()
		m.lastTick, m.lastReceived = now, m.received
	}
	return len(p), nil
}
