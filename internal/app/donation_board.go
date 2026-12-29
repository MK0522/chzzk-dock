package app

import (
	"encoding/json"
	"net/http"
	"unicode/utf8"
)

// Save the board against live server settings, never the dock's other drafts.
func (s *Server) handleDonationBoardPut(w http.ResponseWriter, r *http.Request) {
	session, ok := s.captureBroadcastChannelSession(w, r)
	if !ok {
		return
	}
	s.serveDonationBoardPut(w, r, session)
}

func (s *Server) serveDonationBoardPut(w http.ResponseWriter, r *http.Request, session broadcastChannelSession) {
	var req struct {
		Message      *string `json:"message"`
		WatchPartyNo int64   `json:"watchPartyNo"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if req.Message == nil || utf8.RuneCountInString(*req.Message) > 25 || req.WatchPartyNo <= 0 {
		respondErr(w, http.StatusBadRequest, "전광판 문구와 같이보기를 확인해 주세요.")
		return
	}
	if channel := r.Header.Get("X-ChzzkDock-Channel"); channel != "" && channel != session.channel {
		respondChannelSessionChanged(w)
		return
	}
	s.broadcastSettingsMu.Lock()
	defer s.broadcastSettingsMu.Unlock()
	if !session.prepare(s, w) {
		return
	}
	status, data, err, current := session.call(w, r.Context(), http.MethodGet, nil)
	if !current {
		return
	}
	var live struct {
		Content map[string]json.RawMessage `json:"content"`
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &live) != nil || live.Content == nil {
		respondErr(w, http.StatusBadGateway, "현재 방송 설정을 읽지 못했습니다. 저장하지 않았습니다.")
		return
	}
	var party struct {
		WatchPartyNo      int64           `json:"watchPartyNo"`
		DonationBoardInfo json.RawMessage `json:"donationBoardInfo"`
	}
	if json.Unmarshal(live.Content["watchParty"], &party) != nil || party.WatchPartyNo != req.WatchPartyNo {
		respondErr(w, http.StatusConflict, "선택한 같이보기를 먼저 적용한 뒤 전광판을 저장해 주세요.")
		return
	}
	if len(party.DonationBoardInfo) == 0 || string(party.DonationBoardInfo) == "null" {
		respondErr(w, http.StatusConflict, "현재 같이보기는 전광판을 지원하지 않습니다.")
		return
	}
	message, _ := json.Marshal(*req.Message)
	live.Content["channelDonationBoardMessage"] = message
	// GET returns category/watchParty objects; PUT uses their identifiers.
	if _, exists := live.Content["liveCategory"]; !exists {
		var category map[string]json.RawMessage
		if json.Unmarshal(live.Content["category"], &category) == nil && category != nil {
			live.Content["liveCategory"] = category["categoryId"]
			live.Content["categoryType"] = category["categoryType"]
		}
	}
	live.Content["watchPartyNo"], _ = json.Marshal(party.WatchPartyNo)
	delete(live.Content, "category")
	delete(live.Content, "watchParty")
	body, err := json.Marshal(live.Content)
	if err != nil {
		respondErr(w, http.StatusBadGateway, "현재 설정을 처리하지 못했습니다.")
		return
	}
	status, _, err, current = session.call(w, r.Context(), http.MethodPut, body)
	if !current {
		return
	}
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "전광판을 저장하지 못했습니다. 문구를 확인하고 다시 시도해 주세요.")
		return
	}
	patch, _ := json.Marshal(map[string]any{"channelDonationBoardMessage": *req.Message})
	s.dockAccountMu.RLock()
	if !session.current() {
		s.dockAccountMu.RUnlock()
		respondChannelSessionChanged(w)
		return
	}
	s.advanceBroadcastSettingsRevision()
	revision := s.broadcastSettingsRevision
	s.broadcastLiveSettingsEventForSession(patch, nil, "", revision, session.channel, session.current)
	s.dockAccountMu.RUnlock()
	w.Header().Set("X-ChzzkDock-Revision", revision)
	respondOK(w, map[string]any{"message": *req.Message})
}
