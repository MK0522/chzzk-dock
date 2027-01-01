package app

import (
	"chzzk-dock/internal/core"
	"chzzk-dock/internal/party"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

func (s *Server) notifyRemoteChange(channel, kind string) {
	active, generation := s.dockAccountSnapshot()
	if active != channel {
		return
	}
	current := func() bool {
		id, revision := s.dockAccountSnapshot()
		return id == channel && revision == generation
	}
	if kind == "refresh" {
		s.remoteHistory.invalidate(remoteHistoryAccount{channel, generation})
	}
	emitRemoteFeed(s.sendDockEvent, remoteFeedWire{Channel: channel, Kind: kind, Generation: generation, Local: true}, current)
}

func (s *Server) handleChzzkRemoteStateGet(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.activeChannelSession(w, r)
	if request == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	// Missing fields must not turn into "alerts on" or a made-up 70% volume.
	type setting struct {
		Active, DonationActive, TtsActive, AlertActive *bool
		TtsVolume, AlertVolume, VideoVolume            *int
	}
	var pause, chat, video, mission, videoSetting setting
	var wg sync.WaitGroup
	var unauthorized int
	var mu sync.Mutex
	fetch := func(name string, dst *setting) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, data, err := request(ctx, http.MethodGet, "/manage/v1/channels/"+cid+"/donations/"+name, nil, "")
			if status == http.StatusUnauthorized {
				mu.Lock()
				unauthorized++
				mu.Unlock()
				return
			}
			var response struct {
				Code    int
				Content setting
			}
			if err == nil && status == http.StatusOK && json.Unmarshal(data, &response) == nil && response.Code == http.StatusOK {
				*dst = response.Content
			}
		}()
	}
	fetch("pause-active", &pause)
	fetch("chat-alert-setting", &chat)
	fetch("video-alert-setting", &video)
	fetch("mission-alert-setting", &mission)
	fetch("video-setting", &videoSetting)
	wg.Wait()
	if !current() {
		return
	}
	if unauthorized == 5 {
		respondErr(w, http.StatusUnauthorized, "네이버 세션이 만료되었습니다.")
		return
	}
	values := map[string]*int{
		"tts": chat.TtsVolume, "chatAlert": chat.AlertVolume,
		"video": video.VideoVolume, "videoAlert": video.AlertVolume, "missionAlert": mission.AlertVolume,
	}
	missing := 0
	for _, volume := range values {
		if volume == nil {
			missing++
		}
	}
	if missing == len(values) && pause.Active == nil && videoSetting.DonationActive == nil {
		respondErr(w, http.StatusBadGateway, "알림 설정을 확인하지 못했습니다.")
		return
	}
	status := http.StatusOK
	if missing > 0 || pause.Active == nil || videoSetting.DonationActive == nil || chat.TtsActive == nil || chat.AlertActive == nil || video.AlertActive == nil || mission.AlertActive == nil {
		status = http.StatusPartialContent
	}
	sendJSON(w, map[string]any{
		"paused": pause.Active, "videoDonationActive": videoSetting.DonationActive,
		"canSendCommands": (core.DonationPauseFields{Active: pause.Active}).CommandBlockReason() == "",
		"volumes":         values, "enabled": map[string]*bool{
			"tts": chat.TtsActive, "chatAlert": chat.AlertActive,
			"videoAlert": video.AlertActive, "missionAlert": mission.AlertActive,
		},
	}, status)
}

func remoteCall(w http.ResponseWriter, r *http.Request, request party.PartyRequest, current func() bool, method, path string, body []byte, fallback string) (json.RawMessage, bool) {
	if !current() {
		return nil, false
	}
	status, data, err := core.RequestManagementJSON(r.Context(), request, method, path, body)
	if !current() {
		return nil, false
	}
	if status >= 400 && err == nil {
		respondErr(w, status, extractChzzkMessage(data, fallback))
		return nil, false
	}
	if err == nil && status == http.StatusOK {
		if content, ok := core.ManagementContent(data); ok {
			return content, true
		}
	}
	core.LogWarn("[Remote] %s 응답 확인 실패 (status=%d err=%t bytes=%d)", fallback, status, err != nil, len(data))
	respondErr(w, http.StatusBadGateway, fallback)
	return nil, false
}

func remoteAction(w http.ResponseWriter, r *http.Request, request party.PartyRequest, current func() bool, method, path string, body []byte, fallback string) bool {
	if !current() {
		return false
	}
	status, data, err := core.RequestManagementJSON(r.Context(), request, method, path, body)
	if !current() {
		return false
	}
	if status >= 400 && err == nil {
		respondErr(w, status, extractChzzkMessage(data, fallback))
		return false
	}
	if err == nil && core.ManagementActionOK(status, data) {
		return true
	}
	core.LogWarn("[Remote] %s 응답 확인 실패 (status=%d err=%t bytes=%d)", fallback, status, err != nil, len(data))
	respondErr(w, http.StatusBadGateway, fallback)
	return false
}

func (s *Server) handleChzzkRemoteFeedsGet(w http.ResponseWriter, r *http.Request) {
	size := 20
	if rawSize := strings.TrimSpace(r.URL.Query().Get("size")); rawSize != "" {
		if parsed, convErr := strconv.Atoi(rawSize); convErr == nil && parsed > 0 && parsed <= 100 {
			size = parsed
		}
	}
	typeFilters := strings.TrimSpace(r.URL.Query().Get("typeFilters"))
	if view := r.URL.Query().Get("watch"); remoteHistoryViewToken.MatchString(view) && len(typeFilters) <= 512 && size <= 20 {
		s.serveWatchedRemoteHistory(w, r, view, typeFilters, size)
		return
	}

	cid, request, current := s.activeChannelSession(w, r)
	if request == nil {
		return
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/news-feeds?size=%d", cid, size)
	if typeFilters != "" {
		path += "&typeFilters=" + url.QueryEscape(typeFilters)
	}

	data, ok := remoteCall(w, r, request, current, "GET", path, nil, "알림 피드 조회 실패")
	if !ok {
		return
	}

	var feeds []json.RawMessage
	var paged struct{ Data []json.RawMessage }
	if json.Unmarshal(data, &paged) == nil && paged.Data != nil {
		feeds = paged.Data
	} else if json.Unmarshal(data, &feeds) != nil || feeds == nil {
		respondErr(w, http.StatusBadGateway, "알림 피드 응답을 확인할 수 없습니다.")
		return
	}
	core.AddRemoteMissionActions(feeds)
	core.FilterFeverHistory(feeds)
	respondOK(w, map[string]any{"feeds": feeds})
}

func (s *Server) handleChzzkRemotePausePut(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.activeChannelSession(w, r)
	if request == nil {
		return
	}
	var req struct {
		Active bool `json:"active"`
	}
	if !bindJSON(w, r, &req) {
		return
	}

	body, _ := json.Marshal(core.DonationPauseFields{Active: &req.Active})
	path := core.ManagementPath(cid, core.ManageDonationPause)
	if !remoteAction(w, r, request, current, "PUT", path, body, "알림 정지/재개 변경 실패") {
		return
	}
	s.notifyRemoteChange(cid, "state")
	respondOK(w, map[string]any{"paused": req.Active,
		"canSendCommands": (core.DonationPauseFields{Active: &req.Active}).CommandBlockReason() == "",
	})
}

func (s *Server) handleChzzkRemoteVolumePatch(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.activeChannelSession(w, r)
	if request == nil {
		return
	}
	var req struct {
		Target string `json:"target"`
		Volume int    `json:"volume"`
	}
	if !bindJSON(w, r, &req) {
		return
	}

	vol := req.Volume
	if vol < 0 {
		vol = 0
	} else if vol > 100 {
		vol = 100
	}

	target := strings.ToUpper(strings.TrimSpace(req.Target))
	core.SetRemoteAction(w, target)
	var endpoint, field string
	switch target {
	case "TTS":
		endpoint, field = "chat-alert-setting", "ttsVolume"
	case "CHAT":
		endpoint, field = "chat-alert-setting", "alertVolume"
	case "VIDEO":
		endpoint, field = "video-alert-setting", "videoVolume"
	case "VIDEO_ALERT":
		endpoint, field = "video-alert-setting", "alertVolume"
	case "MISSION":
		endpoint, field = "mission-alert-setting", "alertVolume"
	default:
		respondErr(w, http.StatusBadRequest, "지원하지 않는 볼륨 대상입니다.")
		return
	}

	path := fmt.Sprintf("/manage/v1/channels/%s/donations/%s", cid, endpoint)
	checkPath, active := path, "alertActive"
	if target == "VIDEO" {
		checkPath, active = "/manage/v1/channels/"+cid+"/donations/video-setting", "donationActive"
	} else if target == "TTS" {
		active = "ttsActive"
	}
	settings, ok := remoteCall(w, r, request, current, http.MethodGet, checkPath, nil, "볼륨 설정 조회 실패")
	if !ok {
		return
	}
	var flags map[string]any
	if json.Unmarshal(settings, &flags) != nil || flags[active] != true {
		respondErr(w, http.StatusConflict, "해당 기능이 꺼져 있거나 상태를 확인할 수 없습니다.")
		return
	}
	// Studio patches just the selected slider; don't overwrite edits in another window.
	patchBody, _ := json.Marshal(map[string]int{field: vol})
	if !remoteAction(w, r, request, current, "PATCH", path, patchBody, "볼륨 설정 저장 실패") {
		return
	}
	s.notifyRemoteChange(cid, "state")
	respondOK(w, map[string]any{"target": target, "volume": vol})
}

func (s *Server) handleChzzkRemoteCommandPost(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.activeChannelSession(w, r)
	if request == nil {
		return
	}
	var req struct {
		Command    string `json:"command"`
		DonationID string `json:"donationId"`
		NewsFeedNo any    `json:"newsFeedNo"`
	}
	if !bindJSON(w, r, &req) {
		return
	}

	cmd := strings.ToUpper(strings.TrimSpace(req.Command))
	core.SetRemoteAction(w, cmd)
	var subPath string
	switch cmd {
	case "DONATION_TTS_REPLAY", "SUBSCRIPTION_TTS_REPLAY":
		subPath = "/tts/replay-command"
	case "SKIP", "PLAY", "STOP", "IGNORE":
		subPath = core.ManageDonationCommand
	default:
		respondErr(w, http.StatusBadRequest, "지원하지 않는 리모컨 명령입니다.")
		return
	}

	if cmd != "SKIP" && strings.TrimSpace(req.DonationID) == "" && req.NewsFeedNo == nil {
		respondErr(w, http.StatusBadRequest, "대상 알림을 확인해 주세요.")
		return
	}
	state, ok := remoteCall(w, r, request, current, http.MethodGet, core.ManagementPath(cid, core.ManageDonationPause), nil, "알림 상태 조회 실패")
	if !ok {
		return
	}
	var pause core.DonationPauseFields
	if json.Unmarshal(state, &pause) != nil || pause.CommandBlockReason() != "" {
		respondErr(w, http.StatusConflict, "알림이 정지 중이거나 상태를 확인할 수 없습니다.")
		return
	}
	body, _ := json.Marshal(core.DonationCommandFields{Command: cmd, DonationID: strings.TrimSpace(req.DonationID), NewsFeedNo: req.NewsFeedNo})
	path := core.ManagementPath(cid, subPath)
	if !remoteAction(w, r, request, current, "POST", path, body, "리모컨 명령 전송 실패") {
		return
	}
	s.notifyRemoteChange(cid, "refresh")
	respondOK(w, map[string]any{"status": "ok", "command": cmd})
}

func (s *Server) handleChzzkAdTimelineGet(w http.ResponseWriter, r *http.Request) {
	cid, _, current := s.activeChannelSession(w, r)
	if current == nil {
		return
	}
	st, _, err := s.fetchAdTimelineForDisplay(r.Context(), cid)
	if !current() {
		return
	}
	if err != nil {
		respondErr(w, http.StatusBadGateway, "광고 일정을 확인할 수 없습니다.")
		return
	}
	respondOK(w, core.AdTimelineDisplay(st))
}

func (s *Server) handleChzzkRemoteAdPostponePost(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.activeChannelSession(w, r)
	if request == nil {
		return
	}
	if !s.adPostponeMu.TryLock() {
		respondErr(w, http.StatusConflict, "다른 광고 미루기 요청을 처리 중입니다.")
		return
	}
	defer s.adPostponeMu.Unlock()
	before, _, err := s.fetchAdTimelineState(r.Context(), cid)
	if !current() {
		return
	}
	if err != nil {
		respondErr(w, http.StatusBadGateway, "현재 광고 상태를 확인할 수 없습니다.")
		return
	}
	if !before.CanPostpone() {
		respondErr(w, http.StatusConflict, "현재 상태에서는 중간 광고를 미룰 수 없습니다.")
		return
	}
	path := fmt.Sprintf("/manage/v2/channels/%s/live-ad-schedule/postpone", cid)
	if !remoteAction(w, r, request, current, "POST", path, nil, "중간 광고 미루기 실패") {
		return
	}
	after, _, err := s.fetchAdTimelineState(r.Context(), cid)
	if !current() {
		return
	}
	if err == nil {
		s.adMonitor.NotifyExternalPostpone(after)
	}
	s.notifyRemoteChange(cid, "refresh")
	respondOK(w, map[string]any{"status": "ok", "timeline": core.AdTimelineDisplay(after)})
}

func (s *Server) handleChzzkRemoteMissionPut(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cid, ok := s.requireDonationChannel(w, r)
		if !ok {
			return
		}
		request, current := s.partySession(cid)
		if !current() {
			respondChannelSessionChanged(w)
			return
		}
		if r.Header.Get("X-ChzzkDock-Channel") == "" {
			respondErr(w, http.StatusConflict, "채널을 확인할 수 없습니다. 독을 새로고침해 주세요.")
			return
		}
		var req struct {
			ID json.RawMessage `json:"missionDonationId"`
		}
		if id := strings.TrimSpace(r.URL.Query().Get("missionDonationId")); id != "" {
			req.ID, _ = json.Marshal(id)
		} else if !bindJSON(w, r, &req) {
			return
		}
		if !s.remoteMissionMu.TryLock() {
			respondErr(w, http.StatusConflict, "다른 미션을 처리 중입니다. 잠시 후 다시 확인해 주세요.")
			return
		}
		defer s.remoteMissionMu.Unlock()
		result, status, message := core.ActOnMission(r.Context(), cid, action, req.ID, request, current)
		if status != http.StatusOK {
			respondErr(w, status, message)
			return
		}
		s.notifyRemoteChange(cid, "refresh")
		respondOK(w, struct {
			core.RemoteMission
			Actions core.RemoteMissionActionWindow `json:"dockMissionActions"`
		}{RemoteMission: result, Actions: result.ActionWindow()})
	}
}
