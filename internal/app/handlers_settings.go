package app

import (
	"chzzk-dock/internal/core"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// --- [방송 설정 & 프리셋 핸들러] ---

func (s *Server) handleGetBroadcastPresets(w http.ResponseWriter, r *http.Request) {
	presets, err := core.GetBroadcastPresets()
	if err != nil {
		respondErr(w, http.StatusInternalServerError, "프리셋을 불러오지 못했습니다.")
		return
	}
	respondOK(w, map[string]any{"code": 200, "presets": presets})
}

func (s *Server) handleSaveBroadcastPresets(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Base    []core.BroadcastPreset `json:"base"`
		Presets []core.BroadcastPreset `json:"presets"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	for i, p := range req.Presets {
		name := strings.TrimSpace(p.Name)
		title := strings.TrimSpace(p.Title)
		if name == "" || len([]rune(name)) > 10 {
			respondErr(w, http.StatusBadRequest, fmt.Sprintf("프리셋 #%d의 이름은 1~10자 이내여야 합니다.", i+1))
			return
		}
		if title == "" || len([]rune(title)) > 50 {
			respondErr(w, http.StatusBadRequest, fmt.Sprintf("프리셋 #%d의 제목은 1~50자 이내여야 합니다.", i+1))
			return
		}
		if len(p.Tags) > 5 {
			respondErr(w, http.StatusBadRequest, fmt.Sprintf("프리셋 #%d의 태그는 최대 5개까지 가능합니다.", i+1))
			return
		}
		for _, t := range p.Tags {
			if len([]rune(t)) > 15 {
				respondErr(w, http.StatusBadRequest, fmt.Sprintf("프리셋 #%d의 각 태그는 최대 15자까지 가능합니다.", i+1))
				return
			}
		}
	}
	saved, err := core.SaveBroadcastPresets(req.Base, req.Presets)
	if err == core.ErrPresetsChanged {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		core.LogError("[Settings] Failed to save presets: %v", err)
		respondErr(w, http.StatusInternalServerError, "프리셋 저장에 실패했습니다.")
		return
	}
	respondOK(w, map[string]any{"code": 200, "presets": saved, "message": "프리셋이 성공적으로 저장되었습니다."})
}

func (s *Server) handleGetCategoryFavorites(w http.ResponseWriter, r *http.Request) {
	favs := core.GetCategoryFavorites()
	respondOK(w, map[string]any{"code": 200, "favorites": favs})
}

func (s *Server) handleSaveCategoryFavorites(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Favorites []core.CategoryFavorite `json:"favorites"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if len(req.Favorites) > 8 {
		respondErr(w, http.StatusBadRequest, "카테고리 즐겨찾기는 최대 8개까지만 저장할 수 있습니다.")
		return
	}
	if err := core.SaveCategoryFavorites(req.Favorites); err != nil {
		core.LogError("[Settings] 카테고리 즐겨찾기 저장 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "설정 저장에 실패했습니다.")
		return
	}
	respondOK(w, map[string]any{"code": 200, "favorites": req.Favorites, "message": "카테고리 즐겨찾기가 저장되었습니다."})
	if payload, err := json.Marshal(req.Favorites); err == nil {
		s.broadcastDockEvent("category-favorites", string(payload))
	}
}

func (s *Server) handleUploadThumbnail(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(6 * 1024 * 1024); err != nil {
		respondErr(w, http.StatusBadRequest, "파일을 읽을 수 없습니다 (최대 5MB).")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	file, header, err := r.FormFile("file")
	if err != nil {
		respondErr(w, http.StatusBadRequest, "업로드할 파일이 없습니다.")
		return
	}

	if header.Size > 5*1024*1024 {
		_ = file.Close()
		respondErr(w, http.StatusBadRequest, "이미지 파일 크기는 5MB 이하여야 합니다.")
		return
	}

	pr, pw := io.Pipe()
	mpWriter := multipart.NewWriter(pw)
	contentType := mpWriter.FormDataContentType()
	copyDone := make(chan struct{})
	go func() {
		defer close(copyDone)
		defer file.Close()
		part, pErr := mpWriter.CreateFormFile("file", header.Filename)
		if pErr != nil {
			_ = pw.CloseWithError(pErr)
			return
		}
		if _, cErr := io.Copy(part, file); cErr != nil {
			_ = pw.CloseWithError(cErr)
			return
		}
		if mErr := mpWriter.Close(); mErr != nil {
			_ = pw.CloseWithError(mErr)
			return
		}
		_ = pw.Close()
	}()

	status, respBytes, err := s.doChzzkRequestCtx(
		r.Context(),
		"POST",
		s.naverGameAPIBaseURL+"/nng_main/v1/remote/photo/upload",
		pr,
		contentType,
		true,
	)
	_ = pr.Close()
	<-copyDone
	if status == http.StatusUnauthorized {
		respondErr(w, http.StatusUnauthorized, "로그인 쿠키가 설정되지 않았습니다. 설정에서 로그인하세요.")
		return
	}
	if err != nil {
		respondErr(w, http.StatusBadGateway, "치지직 업로드 서버 연결 실패")
		return
	}

	var uploadResult struct {
		Content []struct {
			URL string `json:"url"`
		} `json:"content"`
	}
	if err := json.Unmarshal(respBytes, &uploadResult); err == nil && len(uploadResult.Content) > 0 && uploadResult.Content[0].URL != "" {
		core.LogInfo("[Thumbnail] 치지직 서버에 썸네일 업로드 완료: %s", uploadResult.Content[0].URL)
		respondOK(w, map[string]any{
			"code":     200,
			"imageUrl": uploadResult.Content[0].URL,
			"message":  "썸네일이 성공적으로 업로드되었습니다.",
		})
		return
	}

	core.LogError("[Thumbnail] 치지직 서버 업로드 응답 실패 (HTTP %d, 바이트 크기: %d)", status, len(respBytes))
	sendJSON(w, map[string]any{
		"code":    500,
		"message": "치지직 서버에서 이미지 URL을 반환하지 않았습니다.",
	}, http.StatusInternalServerError)
}

// --- [시스템 설정 & 윈도우 웹뷰 제어 핸들러] ---

func validateDockPort(w http.ResponseWriter, port int) bool {
	if core.ValidDockPort(port) {
		return true
	}
	respondErr(w, http.StatusBadRequest, fmt.Sprintf("포트 번호는 1024 ~ 65535 사이여야 합니다 (입력값: %d).", port))
	return false
}

func (s *Server) handleCheckPort(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port int `json:"port"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if !validateDockPort(w, req.Port) {
		return
	}
	if req.Port == s.Port() {
		respondOK(w, map[string]any{
			"code":      200,
			"available": true,
			"port":      req.Port,
			"message":   fmt.Sprintf("현재 CHZZK OBS Dock에서 정상 작동 중인 포트(%d)입니다.", req.Port),
		})
		return
	}
	available, pid, procName, err := core.CheckPortAvailable(req.Port)
	if !available {
		if pid == 0 && !errors.Is(err, windows.WSAEADDRINUSE) {
			respondErr(w, http.StatusInternalServerError, "포트를 열 수 없어 점유 여부를 확인하지 못했어요.")
			return
		}
		displayName := procName
		if displayName == "" {
			displayName = "알 수 없는 프로그램"
		}
		if err != nil {
			core.LogWarn("[PortCheck] Port %d unavailable: %v", req.Port, err)
		}
		respondOK(w, map[string]any{
			"code":        409,
			"available":   false,
			"port":        req.Port,
			"occupied_by": displayName,
			"pid":         pid,
			"message":     fmt.Sprintf("포트 %d번은 이미 다른 프로그램('%s', PID %d)에서 사용 중입니다.", req.Port, displayName, pid),
		})
		return
	}
	respondOK(w, map[string]any{"code": 200, "available": true, "port": req.Port, "message": fmt.Sprintf("포트 %d번은 사용 가능합니다.", req.Port)})
}

func (s *Server) handleSavePort(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port    int  `json:"port"`
		Restart bool `json:"restart"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if !validateDockPort(w, req.Port) {
		return
	}
	s.portChange.Lock()
	defer s.portChange.Unlock()
	if s.portChange.restarting {
		respondErr(w, http.StatusConflict, "이미 포트를 변경하고 있습니다.")
		return
	}
	activePort := s.Port()
	restart := req.Restart && req.Port != activePort
	if restart {
		if available, _, _, _ := core.CheckPortAvailable(req.Port); !available {
			respondErr(w, http.StatusConflict, "사용할 수 없는 포트입니다. 다른 포트를 선택해 주세요.")
			return
		}
	}
	if err := core.SaveConfiguredPort(req.Port); err != nil {
		core.LogError("[Settings] Failed to save port: %v", err)
		respondErr(w, http.StatusInternalServerError, "포트 설정을 저장하는 중 오류가 발생했습니다.")
		return
	}
	if restart {
		if err := s.restartExecutor(); err != nil {
			core.LogError("[Main] 재시작 실패: %v", err)
			respondErr(w, http.StatusInternalServerError, "포트는 저장했지만 재시작하지 못했습니다. 기존 서버는 계속 실행됩니다.")
			return
		}
		s.portChange.restarting = true
		respondOK(w, map[string]any{
			"code":             200,
			"port":             req.Port,
			"restart_required": true,
			"restarting":       true,
			"message":          fmt.Sprintf("기본 포트가 %d번으로 설정되었습니다.\n프로그램을 재시작합니다.", req.Port),
		})
		time.AfterFunc(300*time.Millisecond, s.exitApp)
		return
	}
	respondOK(w, map[string]any{
		"code":             200,
		"port":             req.Port,
		"restart_required": req.Port != activePort,
		"message":          fmt.Sprintf("기본 포트가 %d번으로 설정되었습니다.\n프로그램을 재시작하면 새 포트로 작동합니다.", req.Port),
	})
}

func appSettingsControls(st core.AppSettings) map[string]any {
	channel := st.GetUpdateChannel()
	return map[string]any{
		"font_scale":             st.FontScale,
		"donation_banner":        st.DonationBanner == nil || *st.DonationBanner,
		"remote_card_pulse":      st.RemoteCardPulse == nil || *st.RemoteCardPulse,
		"split_stream_options":   st.SplitStreamOptions,
		"dismissed_chat_hints":   st.DismissedChatHints,
		"show_category_stats":    st.ShowCategoryStats,
		"show_viewer_count":      st.IsShowViewerCount(),
		"popup_on_start":         st.IsPopupOnStart(),
		"notify_on_startup":      st.IsNotifyOnStartup(),
		"notify_on_shutdown":     st.IsNotifyOnShutdown(),
		"enable_gpu":             st.IsEnableGPU(),
		"external_browser_guard": st.IsExternalBrowserGuard(),
		"update_channel":         channel,
		"enable_beta_updates":    channel == core.UpdateChannelPreview,
		"auto_check_update":      st.IsAutoCheckUpdate(),
		"watchdog_timeout_sec":   st.WatchdogTimeoutSec,
	}
}

// settings.json의 모든 일반 설정 및 런타임 상태(포트, 기본 브라우저)를 단일 JSON 객체로 반환
func (s *Server) handleAppSettingsGet(w http.ResponseWriter, r *http.Request) {
	st, readErr := core.LoadSettingsWithError()
	data := appSettingsControls(st)
	data["settings_read_failed"] = readErr != nil
	maps.Copy(data, map[string]any{
		"code":                          200,
		"http_port":                     st.HttpPort,
		"active_port":                   s.Port(),
		"configured_port":               st.HttpPort,
		"is_fallback":                   s.isFallbackPort,
		"fallback_reason":               s.portFallbackReason,
		"default_browser":               core.GetDefaultBrowserName(),
		"theme_mode":                    st.GetThemeMode(),
		"remote_filter_colors":          st.RemoteFilterColors,
		"remote_filter_enabled":         st.RemoteFilterEnabled,
		"dismissed_watch_party_notices": st.DismissedWatchPartyNotices,
		"dismissed_beta_notices":        st.DismissedBetaNotices,
		"obs_connect_intro_hidden":      st.OBSConnectIntroHidden,
		"obs_connect_intro_snoozed":     s.obsConnectIntroSnoozed.Load(),
		"collapsed_category_sections":   st.CollapsedCategorySections,
		"overlay_source_columns":        st.OverlaySourceColumns,
	})
	respondOK(w, data)
}

type dockEvent struct {
	name    string
	data    string
	current func() bool // Recheck private feed events after queueing, just before writing.
}

func (s *Server) broadcastDockEvent(name, data string) {
	s.sendDockEvent(dockEvent{name: name, data: data})
	if name == "theme" && s.notifyWindowTheme != nil {
		s.notifyWindowTheme(data)
	}
}

func (s *Server) sendDockEvent(event dockEvent) {
	s.dockEventsMu.Lock()
	for ch, withRemote := range s.dockEventSubs {
		if (event.name == "remote-feed" || event.name == "chat-policy") && !withRemote {
			continue
		}
		select {
		case ch <- event:
		default:
		}
	}
	s.dockEventsMu.Unlock()
}

// handleDockEvents streams settings updates over the existing /events/theme connection.
func (s *Server) handleDockEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	withRemote := remoteFeedEnabled(r)
	ch := make(chan dockEvent, 32)
	s.dockEventsMu.Lock()
	s.dockEventSubs[ch] = withRemote
	s.dockEventsMu.Unlock()
	defer func() {
		s.dockEventsMu.Lock()
		delete(s.dockEventSubs, ch)
		s.dockEventsMu.Unlock()
	}()

	if withRemote {
		defer s.subscribeRemoteFeed()()
	}

	writeSSE := func(format string, args ...any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		flusher.Flush()
		_ = rc.SetWriteDeadline(time.Time{})
		return true
	}

	current := core.LoadSettings().GetThemeMode()
	if !writeSSE("retry: 5000\nid: %s\nevent: theme\ndata: %s\n\n", s.serverInstanceID, current) {
		return
	}

	keepAlive := time.NewTicker(30 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case event := <-ch:
			if (event.name == "remote-feed" && event.current == nil) || (event.current != nil && !event.current()) {
				continue
			}
			if !writeSSE("event: %s\ndata: %s\n\n", event.name, event.data) {
				return
			}
		case <-keepAlive.C:
			if !writeSSE(": ping\n\n") {
				return
			}
		}
	}
}

// 부분 설정(JSON map)을 기존 설정에 안전하게 머지하고 %LOCALAPPDATA%\ChzzkObsDock\settings.json에 즉시 디스크 영속화
func (s *Server) handleAppSettingsPut(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if !bindJSON(w, r, &patch) {
		return
	}
	if len(patch) == 1 && patch["obs_connect_intro_snoozed"] == true {
		s.obsConnectIntroSnoozed.Store(true)
		respondOK(w, map[string]any{"code": 200})
		return
	}
	s.dockSettingsPatchMu.Lock()
	defer s.dockSettingsPatchMu.Unlock()
	themeUpdated := false
	var channel core.UpdateChannel
	if raw, exists := patch["update_channel"]; exists {
		value, _ := raw.(string)
		channel = core.UpdateChannel(value)
		if !channel.Valid() {
			respondErr(w, http.StatusBadRequest, "업데이트 채널을 올바르게 선택해 주세요.")
			return
		}
	}
	watchdog, watchdogChanged := 0, false
	if raw, exists := patch["watchdog_timeout_sec"]; exists {
		v, ok := raw.(float64)
		if !ok || !(v == -1 || v == 0 || (v >= 5 && v <= 86400 && v == float64(int(v)))) {
			respondErr(w, http.StatusBadRequest, "OBS 종료 대기 시간은 -1, 0 또는 5~86400 사이의 정수여야 합니다.")
			return
		}
		watchdog, watchdogChanged = int(v), true
	}
	st, err := core.UpdateSettings(func(st *core.AppSettings) error {
		if v, ok := patch["font_scale"].(float64); ok && v > 0 {
			st.SetFontScale(v)
		}
		if v, ok := patch["theme_mode"].(string); ok {
			st.SetThemeMode(v)
			themeUpdated = true
		}
		if v, ok := patch["donation_banner"].(bool); ok {
			st.DonationBanner = &v
		}
		if v, ok := patch["remote_card_pulse"].(bool); ok {
			st.RemoteCardPulse = &v
		}
		if v, ok := patch["show_category_stats"].(bool); ok {
			st.ShowCategoryStats = v
		}
		if v, ok := patch["split_stream_options"].(bool); ok {
			st.SplitStreamOptions = v
		}
		if hints, ok := patch["dismissed_chat_hints"].(map[string]any); ok {
			seen := make(map[string]bool, 3)
			for _, key := range []string{"mode", "rules", "words"} {
				if st.DismissedChatHints[key] || hints[key] == true {
					seen[key] = true
				}
			}
			st.DismissedChatHints = seen
		}
		if v, ok := patch["show_viewer_count"].(bool); ok {
			st.ShowViewerCount = &v
		}
		if v, ok := patch["auto_check_update"].(bool); ok {
			st.AutoCheckUpdate = &v
		}
		if channel.Valid() {
			st.SetUpdateChannel(channel)
		} else if v, ok := patch["enable_beta_updates"].(bool); ok {
			st.SetEnableBetaUpdates(v)
		}
		if v, ok := patch["enable_gpu"].(bool); ok {
			st.EnableGPU = &v
		}
		if v, ok := patch["external_browser_guard"].(bool); ok {
			st.ExternalBrowserGuard = &v
		}
		if v, ok := patch["popup_on_start"].(bool); ok {
			st.PopupOnStart = &v
		}
		if v, ok := patch["notify_on_startup"].(bool); ok {
			st.NotifyOnStartup = &v
		}
		if v, ok := patch["notify_on_shutdown"].(bool); ok {
			st.NotifyOnShutdown = &v
		}
		if watchdogChanged {
			st.WatchdogTimeoutSec = watchdog
			st.WatchdogDisabled = (watchdog == -1)
		}
		if v, ok := patch["skip_update_version"].(string); ok {
			st.SkipUpdateVersion = v
		}
		if rawColors, exists := patch["remote_filter_colors"]; exists {
			st.RemoteFilterColors = sanitizeRemoteFilterColors(rawColors)
		}
		if rawEnabled, exists := patch["remote_filter_enabled"]; exists {
			st.RemoteFilterEnabled = sanitizeRemoteFilterEnabled(rawEnabled)
		}
		if rawDismissed, exists := patch["dismissed_watch_party_notices"]; exists {
			st.DismissedWatchPartyNotices = sanitizeBoolFlagMap(rawDismissed)
		}
		if v, ok := patch["obs_connect_intro_hidden"].(bool); ok {
			st.OBSConnectIntroHidden = v
		}
		if rawBeta, exists := patch["dismissed_beta_notices"]; exists {
			st.DismissedBetaNotices = sanitizeBoolFlagMap(rawBeta)
		}
		if rawCat, exists := patch["collapsed_category_sections"]; exists {
			st.CollapsedCategorySections = sanitizeBoolFlagMap(rawCat)
		}
		if v, ok := patch["overlay_source_columns"].(float64); ok && (int(v) == 1 || int(v) == 2) {
			st.OverlaySourceColumns = int(v)
		}
		return nil
	})
	if err != nil {
		core.LogError("[Settings] 설정 저장 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "설정 저장에 실패했습니다.")
		return
	}
	if watchdogChanged {
		core.SetWatchdogTimeoutSec(st.WatchdogTimeoutSec)
	}
	if themeUpdated {
		s.broadcastDockEvent("theme", st.GetThemeMode())
	}
	changedControls := appSettingsControls(st)
	_, channelChanged := patch["update_channel"]
	_, legacyChanged := patch["enable_beta_updates"].(bool)
	maps.DeleteFunc(changedControls, func(field string, _ any) bool {
		if field == "update_channel" || field == "enable_beta_updates" {
			return !channelChanged && !legacyChanged
		}
		_, present := patch[field]
		return !present
	})
	if len(changedControls) > 0 {
		if b, err := json.Marshal(changedControls); err == nil {
			s.broadcastDockEvent("app-settings", string(b))
		}
	}
	respondOK(w, map[string]any{"code": 200, "message": "설정이 성공적으로 저장되었습니다.", "settings": st})
}

var (
	hexColorPattern       = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	validRemoteFilterKeys = map[string]bool{"FOLLOW": true, "SUB": true, "DONATION": true, "AD": true, "SHOP": true}
)

func sanitizeRemoteFilterColors(raw any) map[string]string {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	cleaned := make(map[string]string, len(m))
	for k, v := range m {
		if !validRemoteFilterKeys[k] {
			continue
		}
		if s, ok := v.(string); ok && hexColorPattern.MatchString(s) {
			cleaned[k] = strings.ToUpper(s)
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

func sanitizeRemoteFilterEnabled(raw any) map[string]bool {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	cleaned := make(map[string]bool, len(m))
	for k, v := range m {
		if !validRemoteFilterKeys[k] {
			continue
		}
		if b, ok := v.(bool); ok {
			cleaned[k] = b
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

var validNoticeIndexPattern = regexp.MustCompile(`^[0-9a-zA-Z_-]{1,32}$`)

func sanitizeBoolFlagMap(raw any) map[string]bool {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	cleaned := make(map[string]bool, len(m))
	for k, v := range m {
		if !validNoticeIndexPattern.MatchString(k) {
			continue
		}
		if b, ok := v.(bool); ok && b {
			cleaned[k] = true
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	return cleaned
}

// --- [OBS 연동 & 업데이트 핸들러] ---
