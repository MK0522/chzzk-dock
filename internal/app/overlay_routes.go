package app

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"chzzk-dock/internal/core"
)

func respondOverlayWriteErr(w http.ResponseWriter, logContext string, err error, fallbackMsg string) {
	var valErr core.OverlayValidationError
	if errors.As(err, &valErr) {
		respondErr(w, http.StatusBadRequest, valErr.Msg)
		return
	}
	core.LogError("[Overlay] %s 실패: %v", logContext, err)
	respondErr(w, http.StatusInternalServerError, fallbackMsg)
}

func (s *Server) handleOverlayShortcut(w http.ResponseWriter, r *http.Request) {
	handleShortcutRoute(w, r, false)
}

func (s *Server) handleAdPostponeShortcut(w http.ResponseWriter, r *http.Request) {
	handleShortcutRoute(w, r, true)
}

func handleShortcutRoute(w http.ResponseWriter, r *http.Request, isAdPostpone bool) {
	if r.Method == http.MethodPut {
		var shortcut core.OverlayShortcut
		if !bindJSON(w, r, &shortcut) {
			return
		}
		var err error
		if isAdPostpone {
			err = core.SaveAdPostponeShortcut(shortcut)
		} else {
			err = core.SaveOverlayShortcut(shortcut)
		}
		if err != nil {
			respondOverlayWriteErr(w, "단축키 저장", err, "단축키 설정을 저장하지 못했습니다.")
			return
		}
	}
	var shortcut core.OverlayShortcut
	var err error
	if isAdPostpone {
		shortcut, err = core.LoadAdPostponeShortcut()
	} else {
		shortcut, err = core.LoadOverlayShortcut()
	}
	if err != nil {
		core.LogError("[Overlay] 단축키 조회 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "단축키 설정을 불러오지 못했습니다.")
		return
	}
	registered := core.OverlayHotkeyAvailable()
	if isAdPostpone {
		registered = core.AdPostponeHotkeyAvailable()
	}
	respondOK(w, struct {
		core.OverlayShortcut
		Registered bool `json:"registered"`
	}{shortcut, registered})
}

func (s *Server) overlayRevisionToken(revision uint64) string {
	return s.serverInstanceID + "-" + strconv.FormatUint(revision, 10)
}

// The configured policy is not evidence of successful OS application.
// A nil result for an open window means Windows could not verify exclusion.
func overlayCaptureStatus(running map[string]bool) map[string]*bool {
	result := make(map[string]*bool)
	for id, open := range running {
		if open {
			result[id] = core.OverlayCaptureApplied(id)
		}
	}
	return result
}

func (s *Server) readOverlayLayers(w http.ResponseWriter, r *http.Request) {
	var known uint64
	if raw, ok := strings.CutPrefix(r.URL.Query().Get("revision"), s.serverInstanceID+"-"); ok {
		known, _ = strconv.ParseUint(raw, 10, 64)
	}
	view, err := core.ReadOverlayStatus(known)
	if err != nil {
		core.LogError("[Overlay] 레이어 설정 조회 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "오버레이 레이어 설정을 불러오지 못했습니다.")
		return
	}
	running := make(map[string]bool, len(view.IDs))
	for _, id := range view.IDs {
		running[id] = core.OverlayLayerOpen(id)
	}
	result := map[string]any{
		"revision": s.overlayRevisionToken(view.Revision), "running": running, "captureApplied": overlayCaptureStatus(running),
		"mode": core.CurrentOverlayMode(), "hotkey": core.OverlayHotkeyAvailable(),
		"excludeFromCapture": view.ExcludeFromCapture, "captureExcludeSupported": core.SupportsExcludeFromCapture(),
	}
	if view.Layers != nil {
		result["layers"] = view.Layers
	}
	respondOK(w, result)
}

func (s *Server) handleOverlayLayers(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.readOverlayLayers(w, r)
		return
	}
	if r.Method == http.MethodPut {
		s.overlayChanges.Lock()
		defer s.overlayChanges.Unlock()
	}
	layers, err := core.LoadOverlayLayers()
	if err != nil {
		core.LogError("[Overlay] 레이어 설정 조회 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "오버레이 레이어 설정을 불러오지 못했습니다.")
		return
	}
	globalExclude, err := core.LoadOverlayCaptureExclude()
	if err != nil {
		core.LogWarn("[Overlay] 캡처 제외 설정 조회 실패(기본값 사용): %v", err)
		globalExclude = true
	}
	var restartedOpen map[string]bool
	if r.Method == http.MethodPut {
		if expected := r.URL.Query().Get("revision"); expected != "" || r.URL.Query().Get("preserveRuntime") == "1" {
			view, err := core.ReadOverlayStatus(0)
			if err != nil || s.overlayRevisionToken(view.Revision) != expected {
				respondErr(w, http.StatusConflict, "다른 창에서 소스 목록이 변경됐어요. 최신 목록을 확인한 뒤 다시 저장해 주세요.")
				return
			}
		}
		var next []core.OverlayLayer
		if !bindJSONLimit(w, r, 2<<20, &next) {
			return
		}
		// An open editor may still contain the old capture choice or enabled flag.
		if r.URL.Query().Get("preserveRuntime") == "1" {
			for i := range next {
				for _, before := range layers {
					if before.ID != next[i].ID {
						continue
					}
					next[i].ModeOverride = before.ModeOverride
					next[i].Enabled, next[i].RestoreChannel = before.Enabled, before.RestoreChannel
					if globalExclude || !core.SupportsExcludeFromCapture() || before.ID != r.URL.Query().Get("captureId") {
						next[i].ExcludeFromCapture = before.ExcludeFromCapture
					}
					break
				}
			}
		}
		if err := core.SaveOverlayLayers(next); err != nil {
			respondOverlayWriteErr(w, "레이어 설정 저장", err, "오버레이 레이어 설정을 저장하지 못했습니다.")
			return
		}
		core.ApplySavedOverlayModes()
		byID := make(map[string]core.OverlayLayer, len(next))
		for _, layer := range next {
			byID[layer.ID] = layer
		}
		restartedOpen = make(map[string]bool, len(layers))
		var liveUpdated []core.OverlayLayer
		for _, layer := range layers {
			updated, exists := byID[layer.ID]
			if !exists {
				core.CloseOverlayLayer(layer.ID)
				continue
			}
			prevCSS := layer.ModeCSSMap()
			nextCSS := updated.ModeCSSMap()
			cssChanged := prevCSS["0"] != nextCSS["0"] || prevCSS["1"] != nextCSS["1"] || prevCSS["2"] != nextCSS["2"]
			if layer.IsAdHud() {
				core.ApplyOverlayAppearance(updated)
				liveUpdated = append(liveUpdated, updated)
				s.adMonitor.BroadcastConfig(updated)
			} else if layer.Name != updated.Name || layer.URL != updated.URL || cssChanged || layer.LoginLinked() != updated.LoginLinked() {
				if core.OverlayLayerOpen(layer.ID) {
					restartedOpen[layer.ID] = true
					core.RestartOverlayLayer(layer.ID)
				} else {
					core.DiscardParkedOverlayLayer(layer.ID)
				}
			} else {
				core.ApplyOverlayAppearance(updated)
				liveUpdated = append(liveUpdated, updated)
			}
		}
		if len(liveUpdated) > 0 {
			core.ApplyOverlayCaptureExclusions(globalExclude, liveUpdated)
		}
		layers = next
		if layers == nil {
			layers = []core.OverlayLayer{}
		}
		core.OrderOverlayLayers(layers)
		s.adMonitor.NotifyConfigChanged()
	}
	running := make(map[string]bool, len(layers))
	for _, layer := range layers {
		running[layer.ID] = core.OverlayLayerOpen(layer.ID) || restartedOpen[layer.ID]
	}
	view, _ := core.ReadOverlayStatus(0)
	respondOK(w, map[string]any{
		"revision":                s.overlayRevisionToken(view.Revision),
		"layers":                  layers,
		"running":                 running,
		"captureApplied":          overlayCaptureStatus(running),
		"mode":                    core.CurrentOverlayMode(),
		"hotkey":                  core.OverlayHotkeyAvailable(),
		"excludeFromCapture":      globalExclude,
		"captureExcludeSupported": core.SupportsExcludeFromCapture(),
	})
}

func (s *Server) changeOverlayVisibility(layer core.OverlayLayer, show bool, channel string) error {
	if show && layer.ID == "collab-chat" && layer.URL == "" && core.CollabTimingEnabled() {
		core.LogCollabTiming("app", core.NextCollabTimingID(), "overlay_enable", "mark", "ok", 0, 0)
	}
	if show && layer.IsAdHud() {
		core.CloseAdHudPreview()
		s.adMonitor.ClearPendingPreview()
	}
	if show && core.OverlayLayerOpen(layer.ID) {
		return nil
	}
	if err := core.SetOverlayLayerEnabled(layer.ID, show, channel); err != nil {
		return err
	}
	warmChat := layer.ID == "chzzk" && layer.URL == ""
	if show {
		if warmChat && channel == layer.RestoreChannel && core.SetWarmChatOverlayVisible(true) {
			s.adMonitor.NotifyConfigChanged()
			return nil
		}
		if warmChat {
			core.DiscardParkedOverlayLayer(layer.ID)
		}
		warmOwner := ""
		if layer.ID == "collab-chat" && layer.URL == "" {
			warmOwner = channel
		}
		if err := s.startToolWebviewWithCollabWarm("--chat-overlay", channel, warmOwner, layer.ID); err != nil {
			if rollback := core.SetOverlayLayerEnabled(layer.ID, false, ""); rollback != nil {
				core.LogWarn("[Overlay] 실행 실패 후 활성화 되돌림 실패: %v", rollback)
			}
			return err
		}
	} else if !warmChat || !core.SetWarmChatOverlayVisible(false) {
		if layer.ID == "collab-chat" {
			s.cancelCollabOverlayWarm()
		}
		core.CloseOverlayLayer(layer.ID)
	}
	s.adMonitor.NotifyConfigChanged()
	return nil
}

func (s *Server) handleOverlayAction(w http.ResponseWriter, r *http.Request) {
	var action struct {
		ID                        string
		Action                    string
		Mode                      *uint32
		FollowGlobal              bool
		ExcludeFromCapture        *bool
		DonationBackgroundOpacity *int
		WindowOpacity             *int
		BackgroundColor           string
		BackgroundOpacity         *int
		ChatScale                 *int
		HudPosition               string
		HudDurationSec            *int
		CrispAccent               *bool
		PreviewState              string
	}
	if !bindJSON(w, r, &action) {
		return
	}
	if action.Action == "cycle" {
		core.RequestOverlayCycle()
		respondOK(w, map[string]any{"ok": true})
		return
	}
	if action.Action == "mode" {
		if action.Mode == nil || *action.Mode > 2 {
			respondErr(w, http.StatusBadRequest, "모드를 전환할 수 없습니다.")
			return
		}
		mode, confirmed := core.SetOverlayDefaultMode(*action.Mode)
		if !confirmed {
			respondErr(w, http.StatusConflict, "모드 변경을 확인하지 못했어요. 잠시 후 다시 시도해 주세요.")
			return
		}
		respondOK(w, map[string]any{"ok": true, "mode": mode})
		return
	}
	if action.Action == "show" || action.Action == "hide" {
		s.dockAccountMu.RLock()
		defer s.dockAccountMu.RUnlock()
	}
	if action.Action == "layerMode" || action.Action == "layerCapture" || action.Action == "captureExclude" || action.Action == "show" || action.Action == "hide" || action.Action == "adHudPreview" {
		s.overlayChanges.Lock()
		defer s.overlayChanges.Unlock()
	}
	if action.Action == "layerMode" {
		if (action.Mode == nil) != action.FollowGlobal {
			respondErr(w, http.StatusBadRequest, "소스 모드를 선택해 주세요.")
			return
		}
		err := core.SetOverlayLayerMode(action.ID, action.Mode)
		switch {
		case errors.Is(err, os.ErrNotExist):
			respondErr(w, http.StatusNotFound, "레이어를 찾을 수 없습니다.")
		case err != nil:
			respondOverlayWriteErr(w, "레이어 모드", err, "소스 모드를 저장하지 못했습니다.")
		default:
			respondOK(w, map[string]any{"ok": true, "modeOverride": action.Mode, "mode": core.CurrentOverlayMode()})
		}
		return
	}
	if action.Action == "layerCapture" {
		if action.ExcludeFromCapture == nil {
			respondErr(w, http.StatusBadRequest, "캡처 제외 설정 값이 필요합니다.")
			return
		}
		exclude, err := core.SetOverlayLayerCapture(action.ID, *action.ExcludeFromCapture)
		switch {
		case errors.Is(err, core.ErrOverlayCaptureLocked):
			respondErr(w, http.StatusConflict, err.Error())
		case errors.Is(err, os.ErrNotExist):
			respondErr(w, http.StatusNotFound, "레이어를 찾을 수 없습니다.")
		case err != nil:
			respondOverlayWriteErr(w, "레이어 캡처 제외", err, "캡처 제외 설정을 저장하지 못했습니다.")
		default:
			respondOK(w, map[string]any{"ok": true, "excludeFromCapture": exclude})
		}
		return
	}
	if action.Action == "captureExclude" {
		if action.ExcludeFromCapture == nil {
			respondErr(w, http.StatusBadRequest, "캡처 제외 설정 값이 필요합니다.")
			return
		}
		if err := core.SaveOverlayCaptureExclude(*action.ExcludeFromCapture); err != nil {
			core.LogError("[Overlay] 캡처 제외 설정 저장 실패: %v", err)
			respondErr(w, http.StatusInternalServerError, "캡처 제외 설정을 저장하지 못했습니다.")
			return
		}
		if layers, err := core.LoadOverlayLayers(); err == nil {
			core.ApplyOverlayCaptureExclusions(*action.ExcludeFromCapture, layers)
		}
		respondOK(w, map[string]any{"ok": true, "excludeFromCapture": *action.ExcludeFromCapture})
		return
	}
	if action.Action == "adHudSnap" {
		if err := core.SnapOverlayHud(action.HudPosition); err != nil {
			respondOverlayWriteErr(w, "알림 위치 저장", err, "알림 위치를 저장하지 못했습니다.")
			return
		}
		respondOK(w, map[string]any{"ok": true, "hudPosition": action.HudPosition})
		return
	}
	if action.Action == "adHudConfig" {
		bgOpacity := -1
		if action.BackgroundOpacity != nil {
			bgOpacity = *action.BackgroundOpacity
		}
		crisp := true
		if action.CrispAccent != nil {
			crisp = *action.CrispAccent
		}
		s.adMonitor.BroadcastLiveHudConfig(bgOpacity, crisp)
		respondOK(w, map[string]any{"ok": true})
		return
	}
	if action.Action == "adHudPreview" {
		// Preview must never create or overwrite the saved HUD position.
		bgOpacity := -1
		if action.BackgroundOpacity != nil {
			bgOpacity = *action.BackgroundOpacity
		}
		dur := 7
		if action.HudDurationSec != nil {
			dur = *action.HudDurationSec
		}
		crisp := true
		if action.CrispAccent != nil {
			crisp = *action.CrispAccent
		}
		if err := s.adMonitor.TriggerPreview(action.PreviewState, bgOpacity, dur, crisp); err != nil {
			respondErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if !core.OverlayLayerOpen("ad-hud") && !core.OverlayAdHudPreviewOpen() {
			if err := s.launchAdHudPreview(); err != nil {
				core.LogError("[AdHUD] preview window start failed: %v", err)
				respondErr(w, http.StatusInternalServerError, "미리보기 창을 열 수 없습니다.")
				return
			}
		}
		respondOK(w, map[string]any{"ok": true})
		return
	}
	layers, err := core.LoadOverlayLayers()
	if err != nil {
		core.LogError("[Overlay] 레이어 설정 조회 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "오버레이 레이어 설정을 불러오지 못했습니다.")
		return
	}
	for _, layer := range layers {
		if layer.ID != action.ID {
			continue
		}
		switch action.Action {
		case "preview":
			if action.DonationBackgroundOpacity == nil || *action.DonationBackgroundOpacity < 0 || *action.DonationBackgroundOpacity > 100 || action.WindowOpacity == nil || action.BackgroundOpacity == nil || *action.WindowOpacity < 0 || *action.WindowOpacity > 100 || *action.BackgroundOpacity < 0 || *action.BackgroundOpacity > 100 {
				respondErr(w, http.StatusBadRequest, "불투명도는 0~100 사이여야 합니다.")
				return
			}
			if len(action.BackgroundColor) != 7 || action.BackgroundColor[0] != '#' {
				respondErr(w, http.StatusBadRequest, "배경 색상을 확인해 주세요.")
				return
			}
			layer.DonationBackgroundOpacity = action.DonationBackgroundOpacity
			layer.BackgroundColor = action.BackgroundColor
			layer.WindowOpacity = action.WindowOpacity
			layer.BackgroundOpacity = action.BackgroundOpacity
			if action.ChatScale != nil && *action.ChatScale >= 100 && *action.ChatScale <= 170 {
				layer.ChatScale = action.ChatScale
			}
			core.ApplyOverlayAppearance(layer)
			if layer.IsAdHud() && action.CrispAccent != nil {
				s.adMonitor.BroadcastLiveHudConfig(*action.BackgroundOpacity, *action.CrispAccent)
			}
		case "reload":
			if layer.IsAdHud() || !core.ReloadOverlayLayer(layer.ID) {
				respondErr(w, http.StatusConflict, "열린 채팅이나 브라우저 소스를 선택해 주세요.")
				return
			}
		case "show", "hide":
			show := action.Action == "show"
			channel := ""
			if show && layer.RequiresChatChannel() && !core.OverlayLayerOpen(layer.ID) {
				channel = s.resolveChannelIdFromRequest(r)
				if channel == "" {
					respondErr(w, http.StatusBadRequest, "기본 치지직 채팅을 열려면 로그인하고 채널을 선택해 주세요.")
					return
				}
			}
			if err := s.changeOverlayVisibility(layer, show, channel); err != nil {
				respondOverlayWriteErr(w, "레이어 표시 변경", err, "오버레이 표시 설정을 변경하지 못했습니다.")
				return
			}
		default:
			respondErr(w, http.StatusBadRequest, "지원하지 않는 작업입니다.")
			return
		}
		respondOK(w, map[string]any{"ok": true})
		return
	}
	respondErr(w, http.StatusNotFound, "레이어를 찾을 수 없습니다.")
}
