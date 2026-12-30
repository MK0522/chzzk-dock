//go:build windows

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"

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
	settingsMu         sync.Mutex
	cachedSettings     AppSettings
	cachedSettingsPath string
	settingsLoaded     = false
	settingsReadErr    error
)

func AppDataDir() string {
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

func SettingsFilePath() string {
	return filepath.Join(AppDataDir(), "settings.json")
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
	st, _ := LoadSettingsWithError()
	return st
}

func LoadSettingsWithError() (AppSettings, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()

	path := SettingsFilePath()
	if !settingsLoaded || cachedSettingsPath != path {
		s, err := readAppSettings(path)
		settingsReadErr = err
		if err != nil {
			s = defaultAppSettings()
		}
		cachedSettings, cachedSettingsPath, settingsLoaded = s, path, true
	}
	return cachedSettings, settingsReadErr
}

// UpdateSettings serializes load/patch/replace, including other Dock processes.
// A failed read, edit or write leaves the published file and cache untouched.
func UpdateSettings(edit func(*AppSettings) error) (AppSettings, error) {
	return WithLockedSettings(func(path string, s AppSettings) (AppSettings, error) {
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
		if err = WriteFileAtomic(path, data, ".settings-*.tmp"); err != nil {
			return AppSettings{}, err
		}
		cachedSettings, cachedSettingsPath, settingsLoaded = s, path, true
		settingsReadErr = nil
		return s, nil
	})
}

// Serialize the final installer decision with settings writes from all Dock processes.
func WithLockedSettings(use func(string, AppSettings) (AppSettings, error)) (AppSettings, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	path := SettingsFilePath()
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

func WriteFileAtomic(path string, data []byte, pattern string) error {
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

func GetBroadcastPresets() ([]BroadcastPreset, error) {
	st, err := WithLockedSettings(func(_ string, s AppSettings) (AppSettings, error) { return s, nil })
	if st.BroadcastPresets == nil {
		return []BroadcastPreset{}, err
	}
	return st.BroadcastPresets, err
}

var ErrPresetsChanged = errors.New("다른 창에서 프리셋을 변경했습니다. 목록을 다시 열고 확인해 주세요.")

func SaveBroadcastPresets(base, next []BroadcastPreset) ([]BroadcastPreset, error) {
	saved, err := UpdateSettings(func(s *AppSettings) error {
		current := s.BroadcastPresets
		if current == nil {
			current = []BroadcastPreset{}
		}
		if base == nil {
			return ErrPresetsChanged
		}
		if reflect.DeepEqual(base, current) {
			s.BroadcastPresets = next
			return nil
		}
		// A concurrent addition is independent. Edits and deletions require fresh confirmation.
		if len(next) != len(base)+1 || !reflect.DeepEqual(base, next[:len(base)]) {
			return ErrPresetsChanged
		}
		added := next[len(base)]
		for _, p := range current {
			if p.ID == added.ID || p.Name == added.Name {
				return ErrPresetsChanged
			}
		}
		s.BroadcastPresets = append(current, added)
		return nil
	})
	return saved.BroadcastPresets, err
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

// InvalidateSettingsCache clears the cached AppSettings so the next load re-reads disk.
func InvalidateSettingsCache() {
	settingsMu.Lock()
	settingsLoaded = false
	settingsMu.Unlock()
}
