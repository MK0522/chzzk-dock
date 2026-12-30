//go:build windows

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const OverlayRestartCode = 73

// OverlayValidationError marks user-facing input validation errors (safe for HTTP 400).
type OverlayValidationError struct {
	Msg string
}

func (e OverlayValidationError) Error() string { return e.Msg }

type AdHudAlerts struct {
	Warn10m   *bool `json:"warn10m,omitempty"`
	Urgent10s *bool `json:"urgent10s,omitempty"`
	Postponed *bool `json:"postponed,omitempty"`
	Playing   *bool `json:"playing,omitempty"`
}

func (a *AdHudAlerts) Warn10mEnabled() bool   { return a == nil || a.Warn10m == nil || *a.Warn10m }
func (a *AdHudAlerts) Urgent10sEnabled() bool { return a == nil || a.Urgent10s == nil || *a.Urgent10s }
func (a *AdHudAlerts) PostponedEnabled() bool { return a == nil || a.Postponed == nil || *a.Postponed }
func (a *AdHudAlerts) PlayingEnabled() bool   { return a == nil || a.Playing == nil || *a.Playing }

type OverlayLayer struct {
	ModeOverride              *uint32      `json:"modeOverride,omitempty"`
	DonationBackgroundOpacity *int         `json:"donationBackgroundOpacity,omitempty"`
	Enabled                   bool         `json:"enabled,omitempty"`
	RestoreChannel            string       `json:"restoreChannel,omitempty"`
	ID                        string       `json:"id"`
	Name                      string       `json:"name"`
	URL                       string       `json:"url"`
	BackgroundColor           string       `json:"backgroundColor,omitempty"`
	CSS                       string       `json:"css"`
	CSSPass                   string       `json:"cssPass,omitempty"`
	CSSArrange                string       `json:"cssArrange,omitempty"`
	CSSInteract               string       `json:"cssInteract,omitempty"`
	WindowOpacity             *int         `json:"windowOpacity,omitempty"`
	BackgroundOpacity         *int         `json:"backgroundOpacity,omitempty"`
	ChatScale                 *int         `json:"chatScale,omitempty"`
	LinkLogin                 *bool        `json:"linkLogin,omitempty"`
	ExcludeFromCapture        *bool        `json:"excludeFromCapture,omitempty"`
	HudPosition               string       `json:"hudPosition,omitempty"`
	HudDurationSec            *int         `json:"hudDurationSec,omitempty"`
	CrispAccent               *bool        `json:"crispAccent,omitempty"`
	AutoDelayFirst            bool         `json:"autoDelayFirst,omitempty"`
	Alerts                    *AdHudAlerts `json:"alerts,omitempty"`
}

// RequiresChatChannel identifies built-in sources whose URL follows the dock account.
func (layer OverlayLayer) RequiresChatChannel() bool {
	return layer.URL == "" && (layer.ID == "chzzk" || layer.ID == "collab-chat")
}

func (layer OverlayLayer) EffectiveMode(global uint32) uint32 {
	if layer.ModeOverride != nil && *layer.ModeOverride <= uint32(overlayInteract) {
		return *layer.ModeOverride
	}
	return global
}

func (layer OverlayLayer) IsAdHud() bool {
	return layer.ID == "ad-hud"
}

func (layer OverlayLayer) EffectiveHudPosition() string {
	switch layer.HudPosition {
	case "top-left", "top-center", "top-right":
		return layer.HudPosition
	default:
		return "top-center"
	}
}

func (layer OverlayLayer) EffectiveHudDurationSec() int {
	if layer.HudDurationSec == nil {
		return 7
	}
	return min(max(*layer.HudDurationSec, 5), 10)
}

func (layer OverlayLayer) EffectiveCrispAccent() bool {
	return layer.CrispAccent == nil || *layer.CrispAccent
}

func (layer OverlayLayer) ModeCSSMap() map[string]string {
	pass := layer.CSSPass
	arrange := layer.CSSArrange
	interact := layer.CSSInteract
	if pass == "" && arrange == "" && interact == "" && layer.CSS != "" {
		pass = layer.CSS
		arrange = layer.CSS
	}
	return map[string]string{
		"0": pass,
		"1": arrange,
		"2": interact,
	}
}

func (layer OverlayLayer) LoginLinked() bool {
	return layer.LinkLogin == nil || *layer.LinkLogin
}

func (layer OverlayLayer) CaptureExcluded() bool {
	return layer.ExcludeFromCapture == nil || *layer.ExcludeFromCapture
}

func EffectiveCaptureExcluded(globalExclude bool, layer OverlayLayer) bool {
	return globalExclude || layer.CaptureExcluded()
}

var overlayLayerID = regexp.MustCompile("^[a-zA-Z0-9-]{1,48}$")
var (
	overlaySettingsLock   sync.Mutex
	cachedOverlaySettings *overlaySettings
	cachedOverlayDir      string
	cachedOverlayRevision uint64
)

func cloneOverlaySettings(src overlaySettings) overlaySettings {
	dst := src
	dst.Layers = append([]OverlayLayer{}, src.Layers...)
	return dst
}

type overlaySettings struct {
	Layers             []OverlayLayer  `json:"layers"`
	Mode               uint32          `json:"mode"`
	Shortcut           OverlayShortcut `json:"shortcut"`
	AdPostponeShortcut OverlayShortcut `json:"adPostponeShortcut"`
	ExcludeFromCapture *bool           `json:"excludeFromCapture,omitempty"`
}

func defaultOverlaySettings() overlaySettings {
	return overlaySettings{
		Layers: []OverlayLayer{{ID: "chzzk", Name: "치지직 채팅"}},
		Mode:   uint32(overlayPass),
	}
}

func (settings *overlaySettings) normalize() {
	if settings.Layers == nil {
		settings.Layers = []OverlayLayer{}
	}
	if settings.Mode > uint32(overlayInteract) {
		settings.Mode = uint32(overlayPass)
	}
}

func saveOverlaySettingsLocked(settings overlaySettings) error {
	dir := AppDataDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	if err := WriteFileAtomic(filepath.Join(dir, "overlay_settings.json"), data, "overlay-settings-*.tmp"); err != nil {
		return err
	}
	cacheOverlaySettingsLocked(dir, settings)
	return nil
}

func cacheOverlaySettingsLocked(dir string, settings overlaySettings) {
	if cachedOverlaySettings == nil || cachedOverlayDir != dir || !reflect.DeepEqual(cachedOverlaySettings.Layers, settings.Layers) {
		cachedOverlayRevision++
	}
	cloned := cloneOverlaySettings(settings)
	cachedOverlaySettings = &cloned
	cachedOverlayDir = dir
}

func removeLegacyOverlaySettings() {
	for _, name := range []string{"overlay_layers.json", "overlay_mode.json", "overlay_shortcut.json", "overlay_preview_window.json"} {
		_ = os.Remove(filepath.Join(AppDataDir(), name))
	}
}

// loadOverlaySettingsLocked migrates legacy files only after the combined file is written.
func loadOverlaySettingsLocked() (overlaySettings, error) {
	dir := AppDataDir()
	if cachedOverlaySettings != nil && cachedOverlayDir == dir {
		return cloneOverlaySettings(*cachedOverlaySettings), nil
	}
	settings := defaultOverlaySettings()
	data, err := os.ReadFile(filepath.Join(dir, "overlay_settings.json"))
	if err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			return overlaySettings{}, err
		}
		settings.normalize()
		cacheOverlaySettingsLocked(dir, settings)
		return cloneOverlaySettings(settings), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return overlaySettings{}, err
	}

	for _, legacy := range []struct {
		name string
		dst  any
	}{
		{"overlay_layers.json", &settings.Layers},
		{"overlay_mode.json", &settings.Mode},
		{"overlay_shortcut.json", &settings.Shortcut},
	} {
		data, err := os.ReadFile(filepath.Join(dir, legacy.name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return overlaySettings{}, err
		}
		if err := json.Unmarshal(data, legacy.dst); err != nil {
			return overlaySettings{}, err
		}
	}
	settings.normalize()
	if err := saveOverlaySettingsLocked(settings); err != nil {
		return overlaySettings{}, err
	}
	removeLegacyOverlaySettings()
	return settings, nil
}

type OverlayStatusSnapshot struct {
	Revision           uint64
	Layers             []OverlayLayer // nil when the caller already has this revision
	IDs                []string
	ExcludeFromCapture bool
}

// ReadOverlayStatus keeps the cheap runtime data fresh without cloning all
// settings on an unchanged view poll. The cache and revision share one lock.
func ReadOverlayStatus(knownRevision uint64) (OverlayStatusSnapshot, error) {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	if cachedOverlaySettings == nil || cachedOverlayDir != AppDataDir() {
		if _, err := loadOverlaySettingsLocked(); err != nil {
			return OverlayStatusSnapshot{}, err
		}
	}
	settings := cachedOverlaySettings
	view := OverlayStatusSnapshot{Revision: cachedOverlayRevision, IDs: make([]string, 0, len(settings.Layers)),
		ExcludeFromCapture: settings.ExcludeFromCapture == nil || *settings.ExcludeFromCapture}
	for _, layer := range settings.Layers {
		view.IDs = append(view.IDs, layer.ID)
	}
	if knownRevision != view.Revision {
		view.Layers = append([]OverlayLayer{}, settings.Layers...)
	}
	return view, nil
}

func LoadOverlayLayers() ([]OverlayLayer, error) {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	return settings.Layers, err
}

func LoadOverlayMode() (uint32, error) {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	return settings.Mode, err
}

func LoadOverlayCaptureExclude() (bool, error) {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	if err != nil {
		return true, err
	}
	return settings.ExcludeFromCapture == nil || *settings.ExcludeFromCapture, nil
}

func updateOverlaySettings(change func(*overlaySettings)) error {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	if err != nil {
		return err
	}
	change(&settings)
	if err := saveOverlaySettingsLocked(settings); err != nil {
		return err
	}
	removeLegacyOverlaySettings()
	return nil
}

func SaveOverlayCaptureExclude(exclude bool) error {
	return updateOverlaySettings(func(settings *overlaySettings) { settings.ExcludeFromCapture = &exclude })
}

// Update one layer under the same lock as global capture. Never persist a stale
// list from the Stream Deck or relaunch an unrelated window.
func SetOverlayLayerCapture(id string, next bool) (bool, error) {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	if err != nil {
		return false, err
	}
	if !SupportsExcludeFromCapture() || settings.ExcludeFromCapture == nil || *settings.ExcludeFromCapture {
		return false, ErrOverlayCaptureLocked
	}
	for i := range settings.Layers {
		layer := &settings.Layers[i]
		if layer.ID != id {
			continue
		}
		layer.ExcludeFromCapture = &next
		if err := saveOverlaySettingsLocked(settings); err != nil {
			return false, err
		}
		ApplyOverlayCaptureExclusions(false, []OverlayLayer{*layer})
		return next, nil
	}
	return false, os.ErrNotExist
}

var ErrOverlayCaptureLocked = errors.New("캡처에서 전체 숨김 중이거나 Windows에서 개별 설정을 지원하지 않습니다.")

func OverlayCaptureApplied(id string) *bool {
	hwnd := overlayWindow(id)
	if hwnd == 0 {
		return nil
	}
	var affinity uint32
	ok, _, _ := getOverlayDisplayAffinity.Call(hwnd, uintptr(unsafe.Pointer(&affinity)))
	if ok == 0 {
		// Fully opaque editing windows may lack WS_EX_LAYERED. Query the
		// window thread's last successful SetWindowDisplayAffinity instead.
		var applied uintptr
		sent, _, _ := sendOverlayMessage.Call(hwnd, overlayCaptureStatusMessage, 0, 0, 0x0002, 80, uintptr(unsafe.Pointer(&applied)))
		if sent == 0 || (applied != captureAppliedVisible && applied != captureAppliedExcluded) {
			return nil
		}
		excluded := applied == captureAppliedExcluded
		return &excluded
	}
	excluded := affinity == wdaExcludeFromCapture
	return &excluded
}

var getOverlayDisplayAffinity = user32.NewProc("GetWindowDisplayAffinity")

func SetOverlayLayerEnabled(id string, enabled bool, channel string) error {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	if err != nil {
		return err
	}
	for i := range settings.Layers {
		layer := &settings.Layers[i]
		if layer.ID != id {
			continue
		}
		layer.Enabled = enabled
		if enabled {
			layer.RestoreChannel = channel
		}
		return saveOverlaySettingsLocked(settings)
	}
	return os.ErrNotExist
}

func SaveOverlayMode(mode uint32) error {
	if mode > uint32(overlayInteract) {
		return errors.New("잘못된 오버레이 모드입니다.")
	}
	return updateOverlaySettings(func(settings *overlaySettings) { settings.Mode = mode })
}

func overlayURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func overlaySameOrigin(a, b string) bool {
	u, ok := overlayURL(a)
	v, valid := overlayURL(b)
	return ok && valid && u.Scheme == v.Scheme && strings.EqualFold(u.Host, v.Host)
}

func overlaySourceMatches(source, target string, custom bool) bool {
	if !overlaySameOrigin(source, target) {
		return false
	}
	if custom {
		return true
	}
	u, _ := overlayURL(source)
	v, _ := overlayURL(target)
	return strings.TrimRight(u.Path, "/") == strings.TrimRight(v.Path, "/")
}

func SaveOverlayLayers(layers []OverlayLayer) error {
	if len(layers) > 20 {
		return OverlayValidationError{Msg: "레이어는 20개까지 저장할 수 있습니다."}
	}
	seen := make(map[string]bool, len(layers))
	for i := range layers {
		layer := &layers[i]
		if layer.ModeOverride != nil && *layer.ModeOverride > uint32(overlayInteract) {
			return OverlayValidationError{Msg: "올바른 소스 모드를 선택해 주세요."}
		}
		layer.Name = strings.TrimSpace(layer.Name)
		layer.URL = strings.TrimSpace(layer.URL)
		if !overlayLayerID.MatchString(layer.ID) || seen[layer.ID] || layer.Name == "" || len(layer.Name) > 240 ||
			len(layer.CSS) > 64*1024 || len(layer.CSSPass) > 64*1024 || len(layer.CSSArrange) > 64*1024 || len(layer.CSSInteract) > 64*1024 {
			return OverlayValidationError{Msg: "레이어 이름, ID 또는 CSS를 확인해 주세요."}
		}
		for _, opacity := range []*int{layer.WindowOpacity, layer.BackgroundOpacity, layer.DonationBackgroundOpacity} {
			if opacity != nil && (*opacity < 0 || *opacity > 100) {
				return OverlayValidationError{Msg: "불투명도는 0~100 사이여야 합니다."}
			}
		}
		if layer.ChatScale != nil && (*layer.ChatScale < 100 || *layer.ChatScale > 170) {
			return OverlayValidationError{Msg: "채팅 크기는 100~170% 사이여야 합니다."}
		}
		if layer.HudPosition != "" && layer.HudPosition != "top-left" && layer.HudPosition != "top-center" && layer.HudPosition != "top-right" {
			return OverlayValidationError{Msg: "올바른 알림 위치를 선택해 주세요."}
		}
		if layer.HudDurationSec != nil && (*layer.HudDurationSec < 5 || *layer.HudDurationSec > 10) {
			return OverlayValidationError{Msg: "알림 표시 시간은 5~10초 사이여야 합니다."}
		}
		if layer.BackgroundColor != "" {
			if len(layer.BackgroundColor) != 7 || layer.BackgroundColor[0] != '#' {
				return OverlayValidationError{Msg: "올바른 배경 색상을 선택해 주세요."}
			}
			if _, err := strconv.ParseUint(layer.BackgroundColor[1:], 16, 24); err != nil {
				return OverlayValidationError{Msg: "올바른 배경 색상을 선택해 주세요."}
			}
		}
		seen[layer.ID] = true
		if layer.ID == "collab-chat" && layer.URL != "" {
			return OverlayValidationError{Msg: "합방 채팅은 외부 URL을 지정할 수 없습니다."}
		}
		if layer.RequiresChatChannel() || (layer.ID == "ad-hud" && layer.URL == "") {
			continue
		}
		if _, ok := overlayURL(layer.URL); !ok || len(layer.URL) > 4096 {
			return OverlayValidationError{Msg: fmt.Sprintf("%s의 URL은 http:// 또는 https:// 주소여야 합니다.", layer.Name)}
		}
	}
	if layers == nil {
		layers = []OverlayLayer{}
	}
	return updateOverlaySettings(func(settings *overlaySettings) { settings.Layers = layers })
}

func overlayLayerMutex(id string) string {
	if id == "chzzk" {
		return `Local\ChzzkChatOverlayMutex`
	}
	return `Local\ChzzkOverlayLayer-` + id
}

func overlayLayerStateFile(id string) string {
	if id == "chzzk" {
		return "chat_overlay_window.json"
	}
	return "overlay_layer_" + id + ".json"
}

func overlayLayerClass(id string) string {
	if id == "chzzk" {
		return overlayClassName
	}
	return overlayClassName + "-" + id
}

func overlayWindow(id string) uintptr {
	class, err := syscall.UTF16PtrFromString(overlayLayerClass(id))
	if err != nil {
		return 0
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0)
	return hwnd
}

func OverlayLayerOpen(id string) bool {
	hwnd := overlayWindow(id)
	return hwnd != 0 && !overlayWindowParked(hwnd)
}

var sendOverlayMessage = user32.NewProc("SendMessageTimeoutW")

func SetWarmChatOverlayVisible(show bool) bool {
	hwnd := overlayWindow("chzzk")
	if hwnd == 0 {
		return false
	}
	var result, flag uintptr
	if show {
		flag = 1
	}
	ok, _, _ := sendOverlayMessage.Call(hwnd, overlayWarmMessage, flag, 0, 0x0002, 350, uintptr(unsafe.Pointer(&result)))
	return ok != 0 && result == 1
}

func DiscardParkedOverlayLayer(id string) {
	if hwnd := overlayWindow(id); hwnd != 0 && overlayWindowParked(hwnd) {
		sendOverlayMessage.Call(hwnd, WM_CLOSE_VAL, 0, 0, 0x0002, 350, 0)
	}
}

func SetOverlayLayerMode(id string, mode *uint32) error {
	if mode != nil && *mode > uint32(overlayInteract) {
		return OverlayValidationError{Msg: "올바른 소스 모드를 선택해 주세요."}
	}
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	if err != nil {
		return err
	}
	for i := range settings.Layers {
		layer := &settings.Layers[i]
		if layer.ID != id {
			continue
		}
		layer.ModeOverride = mode
		if err := saveOverlaySettingsLocked(settings); err != nil {
			return err
		}
		if hwnd := overlayWindow(id); hwnd != 0 {
			procPostMessageW.Call(hwnd, overlaySetModeMessage, uintptr(layer.EffectiveMode(CurrentOverlayMode())), 0)
		}
		return nil
	}
	return os.ErrNotExist
}

// Serialize updates from the settings HTTP handler and tray thread so an older
// choice cannot land after a newer one. Parked windows receive changes too.
func ApplySavedOverlayModes() {
	overlaySettingsLock.Lock()
	defer overlaySettingsLock.Unlock()
	settings, err := loadOverlaySettingsLocked()
	if err != nil {
		LogWarn("[Chat Overlay] apply modes: %v", err)
		return
	}
	for _, layer := range settings.Layers {
		if hwnd := overlayWindow(layer.ID); hwnd != 0 {
			procPostMessageW.Call(hwnd, overlaySetModeMessage, uintptr(layer.EffectiveMode(CurrentOverlayMode())), 0)
		}
	}
}

func ApplyOverlayAppearance(layer OverlayLayer) {
	if hwnd := overlayWindow(layer.ID); hwnd != 0 {
		window, background := 100, 0
		if layer.WindowOpacity != nil {
			window = *layer.WindowOpacity
		}
		if layer.BackgroundOpacity != nil {
			background = *layer.BackgroundOpacity
		}
		color := uint64(0x141517)
		if len(layer.BackgroundColor) == 7 {
			if parsed, err := strconv.ParseUint(layer.BackgroundColor[1:], 16, 24); err == nil {
				color = parsed
			}
		}
		donation := 100
		if layer.DonationBackgroundOpacity != nil {
			donation = *layer.DonationBackgroundOpacity
		}
		chatScale := 100
		if layer.ChatScale != nil {
			chatScale = min(max(*layer.ChatScale, 100), 170)
		}
		appearance := overlayAppearance{window: min(max(window, 0), 100), background: min(max(background, 0), 100),
			donation: min(max(donation, 0), 100), scale: chatScale, color: uint32(color)}
		wParam, lParam := appearance.pack()
		procPostMessageW.Call(hwnd, overlayBatchAppearanceMessage, wParam, lParam)
	}
}

func CloseOverlayLayer(id string) {
	if hwnd := overlayWindow(id); hwnd != 0 {
		procPostMessageW.Call(hwnd, WM_CLOSE_VAL, 0, 0)
	}
}

func ReloadOverlayLayer(id string) bool {
	if hwnd := overlayWindow(id); hwnd != 0 {
		ok, _, _ := procPostMessageW.Call(hwnd, overlayReloadMessage, 0, 0)
		return ok != 0
	}
	return false
}

func RestartOverlayLayer(id string) {
	if hwnd := overlayWindow(id); hwnd != 0 {
		procPostMessageW.Call(hwnd, overlayRestartMessage, 0, 0)
	}
}

func OrderOverlayLayers(layers []OverlayLayer) {
	for i := len(layers) - 1; i >= 0; i-- {
		if hwnd := overlayWindow(layers[i].ID); hwnd != 0 {
			procSetWindowPos.Call(hwnd, HWND_TOPMOST_VAL, 0, 0, 0, 0, 0x0013) // no move, size, or activation
		}
	}
}

func ApplyOverlayCaptureExclusions(globalExclude bool, layers []OverlayLayer) {
	for _, layer := range layers {
		if hwnd := overlayWindow(layer.ID); hwnd != 0 {
			flag := uintptr(0)
			if EffectiveCaptureExcluded(globalExclude, layer) {
				flag = 1
			}
			procPostMessageW.Call(hwnd, overlayCaptureMessage, flag, 0)
		}
	}
}

func hudPositionCode(position string) int {
	switch position {
	case "top-left":
		return 0
	case "top-right":
		return 2
	default:
		return 1
	}
}

func OverlayAdHudPreviewOpen() bool { return overlayWindow("ad-hud-preview") != 0 }

func CloseAdHudPreview() { CloseOverlayLayer("ad-hud-preview") }

func hudSnapCoords(work RECT, width int32, posCode int) (int32, int32) {
	const margin = int32(16)
	x := work.Left + (work.Right-work.Left-width)/2
	switch posCode {
	case 0:
		x = work.Left + margin
	case 2:
		x = work.Right - width - margin
	}
	return x, work.Top + margin
}

func SnapOverlayHud(position string) error {
	if position != "top-left" && position != "top-center" && position != "top-right" {
		return OverlayValidationError{Msg: "올바른 알림 위치를 선택해 주세요."}
	}
	code := hudPositionCode(position)
	if hwnd := overlayWindow("ad-hud-preview"); hwnd != 0 {
		procPostMessageW.Call(hwnd, overlayHudSnapMessage, uintptr(code), 0)
	}
	if hwnd := overlayWindow("ad-hud"); hwnd != 0 {
		procPostMessageW.Call(hwnd, overlayHudSnapMessage, uintptr(code), 0)
		return nil
	}
	state := loadToolWindowState(overlayLayerStateFile("ad-hud"), 360, 88, minOverlayWidth, minOverlayHeight)
	var match overlayMonitorMatch
	if home := state.OverlayHome; home != nil && home.Device != "" {
		match.device = home.Device
		enumOverlayMonitors.Call(0, 0, matchOverlayMonitor, uintptr(unsafe.Pointer(&match)))
	}
	work, device := match.work, match.device
	if !match.found {
		primaryRect := RECT{Right: 1, Bottom: 1}
		monitor, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&primaryRect)), 1 /* MONITOR_DEFAULTTOPRIMARY */)
		var ok bool
		work, device, ok = overlayMonitorWork(monitor)
		if !ok {
			return errors.New("알림을 표시할 모니터를 확인하지 못했습니다.")
		}
	}
	x, y := hudSnapCoords(work, int32(state.Width), code)
	x, y = overlayPositionInWorkArea(RECT{Right: int32(state.Width), Bottom: int32(state.Height)}, work, x, y)
	state.X = int(x)
	state.Y = int(y)
	if device != "" {
		state.OverlayHome = &overlayMonitorHome{Device: device, X: x - work.Left, Y: y - work.Top}
	}
	saveToolWindowState(overlayLayerStateFile("ad-hud"), state)
	return nil
}

func RunOverlayLayerWithOptions(channelID, id string, previewOnly bool) error {
	layers, err := LoadOverlayLayers()
	if err != nil {
		return err
	}
	var matched *OverlayLayer
	for i := range layers {
		if layers[i].ID == id {
			matched = &layers[i]
			break
		}
	}
	if matched == nil && id == "ad-hud" && previewOnly {
		def := OverlayLayer{ID: "ad-hud", Name: "중간 광고 알림"}
		matched = &def
	}
	if matched != nil {
		layer := *matched
		if layer.ID == "ad-hud" {
			port := strings.TrimSpace(os.Getenv("CHZZK_DOCK_PORT"))
			if port == "" {
				port = strconv.Itoa(GetConfiguredPort())
			}
			title := strings.TrimSpace(layer.Name)
			if title == "" {
				title = "중간 광고 알림"
			}
			targetURL := fmt.Sprintf("http://127.0.0.1:%s/ui/ad-hud/index.html", port)
			classID := layer.ID
			if previewOnly {
				targetURL += "?preview=1"
				classID = "ad-hud-preview"
			}
			cfg := ToolWebviewConfig{
				Title:            title,
				ClassName:        overlayLayerClass(classID),
				MutexName:        overlayLayerMutex(classID),
				StateFileName:    overlayLayerStateFile(layer.ID),
				DefaultWidth:     360,
				DefaultHeight:    88,
				TargetURL:        targetURL,
				ProfileDir:       filepath.Join(AppDataDir(), "overlay_profiles", layer.ID),
				ChatOverlay:      true,
				CustomOverlay:    true,
				OverlayLayer:     layer,
				AdHudPreviewOnly: previewOnly,
			}
			RunToolWebview(cfg)
			return nil
		}
		if layer.RequiresChatChannel() {
			if channelID == "" || (layer.ID == "collab-chat" && !ValidCollabChannelID(channelID)) {
				return errors.New("치지직 채널을 선택해 주세요.")
			}
			runChatWebview(channelID, true, layer)
			return nil
		}
		target, ok := overlayURL(layer.URL)
		if !ok || !overlayLayerID.MatchString(layer.ID) {
			return errors.New("오버레이 레이어를 찾을 수 없습니다.")
		}
		if target.Path == "" {
			target.Path = "/"
		}
		cfg := ToolWebviewConfig{
			Title: layer.Name, ClassName: overlayLayerClass(layer.ID),
			MutexName:     overlayLayerMutex(layer.ID),
			StateFileName: overlayLayerStateFile(layer.ID),
			DefaultWidth:  440, DefaultHeight: 720,
			TargetURL: target.String(), ProfileDir: filepath.Join(AppDataDir(), "overlay_profiles", layer.ID),
			ChatOverlay: true, CustomOverlay: true,
			OverlayLayer: layer,
		}
		if isChzzkChatURL(cfg.TargetURL) {
			configureOverlayLogin(&cfg, layer)
		}
		RunToolWebview(cfg)
		return nil
	}
	return errors.New("오버레이 레이어를 찾을 수 없습니다.")
}

func configureOverlayLogin(cfg *ToolWebviewConfig, layer OverlayLayer) {
	if layer.LoginLinked() {
		cfg.CookieInjector = injectUserSessionCookies
		// Keep overlays on their own UserDataFolder because overlays pass GetOverlayBrowserArgs(),
		// whereas webview_profile windows (--chat, --remote, --login) share GetSharedBrowserArgs().
		cfg.ProfileDir = filepath.Join(AppDataDir(), "overlay_profiles", layer.ID)
		return
	}
	cfg.CookieInjector = nil
	// The signed-in WebView profile can already contain cookies. Use a separate one.
	cfg.ProfileDir = filepath.Join(AppDataDir(), "overlay_profiles_anonymous", layer.ID)
}

func isChzzkChatURL(raw string) bool {
	u, ok := overlayURL(raw)
	if !ok || u.Scheme != "https" || !strings.EqualFold(u.Host, "chzzk.naver.com") {
		return false
	}
	cleaned := path.Clean("/" + u.Path)
	parts := strings.Split(strings.Trim(cleaned, "/"), "/")
	return len(parts) == 3 && parts[0] == "live" && parts[1] != "" && parts[2] == "chat"
}

func overlayScriptFor(chzzkChat bool, css any, stateArguments string) string {
	body, _ := json.Marshal(css)
	return fmt.Sprintf("(%s)(%t, %s, [%s]);", chatOverlayScript, chzzkChat, body, stateArguments)
}
