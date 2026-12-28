package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"unicode/utf8"
)

// Save the board against live server settings, never the dock's other drafts.
func (s *Server) handleDonationBoardPut(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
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
	if channel := r.Header.Get("X-ChzzkDock-Channel"); channel != "" && channel != cid {
		respondErr(w, http.StatusConflict, "계정이 변경되었습니다. 다시 확인해 주세요.")
		return
	}
	s.broadcastSettingsMu.Lock()
	defer s.broadcastSettingsMu.Unlock()
	path := fmt.Sprintf("/manage/v1/channels/%s/live-setting/normal", cid)
	status, data, err := s.callChzzkCtx(r.Context(), http.MethodGet, path, nil, true)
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
	status, _, err = s.callChzzkCtx(r.Context(), http.MethodPut, path, body, true)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "전광판을 저장하지 못했습니다. 문구를 확인하고 다시 시도해 주세요.")
		return
	}
	s.broadcastSettingsSequence++
	s.broadcastSettingsRevision = fmt.Sprintf("%s:%d", s.broadcastSettingsEpoch, s.broadcastSettingsSequence)
	patch, _ := json.Marshal(map[string]any{"channelDonationBoardMessage": *req.Message})
	s.broadcastLiveSettingsEvent(patch, nil, "", s.broadcastSettingsRevision, cid)
	w.Header().Set("X-ChzzkDock-Revision", s.broadcastSettingsRevision)
	respondOK(w, map[string]any{"message": *req.Message})
}
