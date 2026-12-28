package app

import (
	"chzzk-dock/internal/party"
	"bytes"
	"chzzk-dock/internal/core"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

func (s *Server) fetchChatModeFromChzzk(channelId string) (*CleanChatMode, error) {
	path := core.ManagementPath(channelId, core.ManageChatMode)
	status, data, err := s.callChzzk("GET", path, nil, true)
	if err != nil || status != http.StatusOK {
		if err != nil {
			core.LogWarn("[BFF] 채팅 설정 조회 실패 (status: %d): %v", status, err)
		}
		return nil, fmt.Errorf("채팅 설정 조회 실패 (status: %d)", status)
	}

	var raw struct{ Content core.ChatModeFields }
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("채팅 설정 파싱 실패: %w", err)
	}

	if !raw.Content.Complete() {
		return nil, fmt.Errorf("채팅 설정 응답에 상태가 없습니다")
	}
	return &CleanChatMode{
		EmojiOnly: *raw.Content.ChatEmojiMode,
		SlowSec:   *raw.Content.ChatSlowModeSec,
	}, nil
}

func (s *Server) updateChatModeOnChzzk(channelID, field string, patch core.ChatModeFields, failure string) error {
	body, _ := json.Marshal(patch)
	status, _, err := s.callChzzk("PATCH", core.ManagementPath(channelID, core.ManageChatMode+field), body, true)
	if err != nil || status != http.StatusOK {
		return fmt.Errorf("%s (status: %d)", failure, status)
	}
	return nil
}

// 후원

func (s *Server) handleChzzkChatModeGet(w http.ResponseWriter, r *http.Request) {
	handleChzzkGet(w, r, s.requireDonationChannel, s.fetchChatModeFromChzzk)
}

func (s *Server) handleChzzkChatEmojiPut(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireDonationChannel(w, r)
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if err := s.updateChatModeOnChzzk(cid, "/emoji", core.ChatModeFields{ChatEmojiMode: &req.Enabled}, "이모티콘 전용 모드 변경 실패"); err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.respondUpdatedChatMode(w, cid)
}

func (s *Server) handleChzzkChatSlowPut(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireDonationChannel(w, r)
	if !ok {
		return
	}
	var req struct {
		SlowSec int `json:"slowSec"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if err := s.updateChatModeOnChzzk(cid, "/slow", core.ChatModeFields{ChatSlowModeSec: &req.SlowSec}, "저속 모드 변경 실패"); err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.respondUpdatedChatMode(w, cid)
}

func (s *Server) respondUpdatedChatMode(w http.ResponseWriter, cid string) {
	mode, err := s.fetchChatModeFromChzzk(cid)
	if err != nil {
		respondErr(w, http.StatusBadGateway, "채팅 모드 변경 결과 확인 실패")
		return
	}
	if cid != s.GetCachedActiveChannelId() {
		respondChannelSessionChanged(w)
		return
	}
	data, _ := json.Marshal(struct {
		ChannelID string `json:"channelId"`
		*CleanChatMode
	}{cid, mode})
	s.broadcastDockEvent("chat-mode", string(data))
	respondOK(w, mode)
}

// 후원 제어 핸들러

type chatRulePatch struct {
	ChatAvailableGroup            *string `json:"chatAvailableGroup"`
	MinFollowerMinute             *int    `json:"minFollowerMinute"`
	AllowSubscriberInFollowerMode *bool   `json:"allowSubscriberInFollowerMode"`
}

func readChatRule(ctx context.Context, request party.PartyRequest, path string) (CleanChatRule, map[string]json.RawMessage, error) {
	status, data, err := request(ctx, http.MethodGet, path, nil, "")
	var raw struct {
		Content json.RawMessage `json:"content"`
	}
	var live map[string]json.RawMessage
	var rule chatRulePatch
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &raw) != nil ||
		json.Unmarshal(raw.Content, &rule) != nil || json.Unmarshal(raw.Content, &live) != nil ||
		rule.ChatAvailableGroup == nil || rule.MinFollowerMinute == nil || rule.AllowSubscriberInFollowerMode == nil {
		return CleanChatRule{}, nil, fmt.Errorf("채팅 규칙 조회 실패")
	}
	return CleanChatRule{
		ChatAvailableGroup:            *rule.ChatAvailableGroup,
		MinFollowerMinute:             *rule.MinFollowerMinute,
		AllowSubscriberInFollowerMode: *rule.AllowSubscriberInFollowerMode,
	}, live, nil
}

func (s *Server) handleChzzkChatRuleGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireDonationChannel(w, r)
	if !ok {
		return
	}
	request, current := s.partySession(cid)
	path := fmt.Sprintf("/manage/v1/channels/%s/live-setting/chat", cid)
	rule, _, err := readChatRule(r.Context(), request, path)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if !current() {
		respondChannelSessionChanged(w)
		return
	}
	respondOK(w, rule)
}

// 여러 독이 동시에 서로 다른 항목을 바꿔도 앞서 저장한 값 위에 적용한다.
func (s *Server) handleChzzkChatRulePut(w http.ResponseWriter, r *http.Request) {
	var patch chatRulePatch
	if !bindJSON(w, r, &patch) {
		return
	}
	if patch.ChatAvailableGroup == nil && patch.MinFollowerMinute == nil && patch.AllowSubscriberInFollowerMode == nil {
		respondErr(w, http.StatusBadRequest, "변경할 채팅 설정이 없습니다.")
		return
	}
	s.chatRuleMu.Lock()
	defer s.chatRuleMu.Unlock()
	cid, ok := s.requireDonationChannel(w, r)
	if !ok {
		return
	}
	request, current := s.partySession(cid)
	path := fmt.Sprintf("/manage/v1/channels/%s/live-setting/chat", cid)
	_, live, err := readChatRule(r.Context(), request, path)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if patch.ChatAvailableGroup != nil {
		switch *patch.ChatAvailableGroup {
		case "ALL", "FOLLOWER", "MANAGER":
			live["chatAvailableGroup"], _ = json.Marshal(*patch.ChatAvailableGroup)
		default:
			respondErr(w, http.StatusBadRequest, "채팅 참여 권한을 확인해 주세요.")
			return
		}
	}
	if patch.MinFollowerMinute != nil {
		switch *patch.MinFollowerMinute {
		case 0, 5, 10, 30, 60:
			live["minFollowerMinute"], _ = json.Marshal(*patch.MinFollowerMinute)
		default:
			respondErr(w, http.StatusBadRequest, "팔로우 기간을 확인해 주세요.")
			return
		}
	}
	if patch.AllowSubscriberInFollowerMode != nil {
		live["allowSubscriberInFollowerMode"], _ = json.Marshal(*patch.AllowSubscriberInFollowerMode)
	}
	if !current() {
		respondChannelSessionChanged(w)
		return
	}
	body, _ := json.Marshal(live)
	status, _, err := request(r.Context(), http.MethodPut, path, bytes.NewReader(body), "application/json")
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "채팅 규칙 변경 실패")
		return
	}
	rule, _, err := readChatRule(r.Context(), request, path)
	if err != nil {
		respondErr(w, http.StatusBadGateway, "채팅 규칙 변경 결과 확인 실패")
		return
	}
	if !current() {
		respondChannelSessionChanged(w)
		return
	}
	event, _ := json.Marshal(struct {
		ChannelID string `json:"channelId"`
		CleanChatRule
	}{cid, rule})
	s.broadcastDockEvent("chat-rule", string(event))
	respondOK(w, rule)
}
