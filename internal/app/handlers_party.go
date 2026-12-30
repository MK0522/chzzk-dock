package app

import (
	"chzzk-dock/internal/core"
	"chzzk-dock/internal/party"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func extractInviteTokenFromContent(data []byte) string {
	var raw struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(data, &raw) != nil || len(raw.Content) == 0 {
		return ""
	}
	var obj struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(raw.Content, &obj) == nil && obj.Token != "" {
		return obj.Token
	}
	var direct string
	if json.Unmarshal(raw.Content, &direct) == nil {
		return direct
	}
	return ""
}

func (s *Server) handleChzzkRemotePartyGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}

	path := fmt.Sprintf("/manage/v1/channels/%s/party", cid)
	data, ok := s.callChzzkCheckedCtx(r.Context(), w, "GET", path, nil, "파티 상태 조회 실패")
	if !ok {
		return
	}

	var raw party.PartyState
	if err := json.Unmarshal(data, &raw); err != nil {
		respondErr(w, http.StatusBadGateway, "파티 응답 파싱 실패")
		return
	}

	if !raw.Content.Participating || raw.Content.Info == nil {
		respondOK(w, map[string]any{
			"participating": false,
			"partyNo":       0,
			"partyName":     "",
			"status":        "",
			"isHost":        false,
			"memberCount":   0,
			"inviteToken":   "",
			"inviteUrl":     "",
			"members":       []party.PartyMember{},
			"myChannelId":   cid,
		})
		return
	}

	info := raw.Content.Info
	isHost := info.IsHost || (info.Host != nil && info.Host.ChannelID == cid)
	members := raw.Members(cid)
	if r.URL.Query().Get("includeLive") == "1" && info.PartyNo > 0 && s.resolveActiveChannelId() == cid {
		party.ApplyPartyMemberLive(members, channelIdRegex.MatchString, func(ctx context.Context, channel string) (string, error) {
			status, err := s.fetchLiveStatusForDisplay(ctx, channel)
			if err != nil || status == nil {
				return "", err
			}
			return status.Status, nil
		}, func(key string, live bool) {
			update, _ := json.Marshal(map[string]any{"key": key, "live": live})
			s.broadcastDockEvent("party-member-live", string(update))
		})
	}

	memberCount := info.MemberCount
	if memberCount <= 0 {
		memberCount = len(members)
	}

	inviteToken := ""
	inviteURL := ""
	if isHost && info.PartyNo > 0 {
		tokPath := fmt.Sprintf("/manage/v1/channels/%s/parties/%d/invitation/token", cid, info.PartyNo)
		if tStatus, tData, tErr := s.callChzzkCtx(r.Context(), "GET", tokPath, nil, true); tErr == nil && tStatus == http.StatusOK {
			inviteToken = extractInviteTokenFromContent(tData)
			if inviteToken != "" {
				inviteURL = "https://studio.chzzk.naver.com/party-invite/" + inviteToken
			}
		}
	}

	respondOK(w, map[string]any{
		"participating": true,
		"partyNo":       info.PartyNo,
		"partyName":     info.PartyName,
		"status":        info.Status,
		"isHost":        isHost,
		"memberCount":   memberCount,
		"inviteToken":   inviteToken,
		"inviteUrl":     inviteURL,
		"members":       members,
		"myChannelId":   cid,
	})
}

// Pin each party request to its original credentials; never follow a redirect with them.
func (s *Server) partySession(cid string) (party.PartyRequest, func() bool) {
	_, revision := s.dockAccountSnapshot()
	cfg := core.LoadConfig()
	client := *s.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	current := func() bool {
		active := core.LoadConfig()
		activeID, activeRevision := s.dockAccountSnapshot()
		return activeID == cid && activeRevision == revision && cfg.NidAut != "" && cfg.NidSes != "" &&
			active.NidAut == cfg.NidAut && active.NidSes == cfg.NidSes
	}
	request := func(ctx context.Context, method, path string, body io.Reader, contentType string) (int, []byte, error) {
		return doChzzkRequestWithConfig(ctx, &client, method, s.chzzkAPIBaseURL+path, body, contentType, &cfg)
	}
	return request, current
}

type partyCall func(context.Context, string, string) (int, []byte, error)

func readParty(ctx context.Context, call partyCall, path string) *party.PartyState {
	status, data, err := call(ctx, http.MethodGet, path)
	var state party.PartyState
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &state) != nil {
		return nil
	}
	return &state
}

func startWaitingParty(ctx context.Context, cid string, partyNo int64, call partyCall, current func() bool) (int, string) {
	path := fmt.Sprintf("/manage/v1/channels/%s/party", cid)
	if !current() {
		return http.StatusConflict, "선택한 계정이 바뀌었습니다."
	}
	before := readParty(ctx, call, path)
	if !current() {
		return http.StatusConflict, "선택한 계정이 바뀌었습니다."
	}
	if before == nil {
		return http.StatusBadGateway, "파티 상태를 확인하지 못했습니다."
	}
	if !before.HostedBy(cid, partyNo) || !strings.EqualFold(strings.TrimSpace(before.Content.Info.Status), "WAITING") {
		return http.StatusConflict, "현재 방장인 대기 파티만 시작할 수 있습니다."
	}
	hasGuest := false
	for _, guest := range before.Content.Info.Guests {
		if guest.ChannelID != "" && guest.ChannelID != cid {
			hasGuest = true
			break
		}
	}
	if !hasGuest {
		return http.StatusConflict, "게스트가 1명 이상 필요합니다."
	}

	status, data, err := call(ctx, http.MethodPut, path+"/start")
	var ack struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if !current() {
		return http.StatusConflict, "계정이 바뀌었습니다. 파티 상태를 다시 확인해 주세요."
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &ack) != nil ||
		ack.Code != http.StatusOK || ack.Message != "SUCCESS" {
		return http.StatusBadGateway, "파티 시작을 확인하지 못했습니다. 다시 누르기 전에 파티 상태를 확인해 주세요."
	}
	after := readParty(ctx, call, path)
	if !current() {
		return http.StatusConflict, "계정이 바뀌었습니다. 파티 상태를 다시 확인해 주세요."
	}
	if !after.HostedBy(cid, partyNo) {
		return http.StatusBadGateway, "시작 응답을 받았지만 같은 파티의 현재 상태를 확인하지 못했습니다."
	}
	state := strings.TrimSpace(after.Content.Info.Status)
	if state == "" || strings.EqualFold(state, "WAITING") {
		return http.StatusBadGateway, "시작 응답을 받았지만 파티 진행 상태를 확인하지 못했습니다."
	}

	return http.StatusOK, ""
}

func (s *Server) handleChzzkRemotePartyStartPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChannelID string `json:"channelId"`
		PartyNo   int64  `json:"partyNo"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if req.PartyNo <= 0 || !channelIdRegex.MatchString(req.ChannelID) {
		respondErr(w, http.StatusBadRequest, "파티 또는 채널 식별자가 올바르지 않습니다.")
		return
	}
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	if req.ChannelID != cid {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	s.runPartyMutation(w, r, cid, func(ctx context.Context, call partyCall, current func() bool) (int, string) {
		status, message := startWaitingParty(ctx, cid, req.PartyNo, call, current)
		if status == http.StatusOK {
			core.LogInfo("[Party] 파티 시작 완료 (channel=%s, partyNo=%d)", cid, req.PartyNo)
		} else {
			core.LogWarn("[Party] 파티 시작 거부/실패 (channel=%s, partyNo=%d, status=%d, msg=%s)", cid, req.PartyNo, status, message)
		}
		return status, message
	})
}

func (s *Server) runPartyMutation(w http.ResponseWriter, r *http.Request, cid string, mutate func(context.Context, partyCall, func() bool) (int, string)) {
	release, ok := party.BeginPartyMutation(cid)
	if !ok {
		respondErr(w, http.StatusConflict, "다른 파티 요청을 이미 처리하고 있습니다.")
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	request, current := s.partySession(cid)
	call := func(ctx context.Context, method, path string) (int, []byte, error) {
		return request(ctx, method, path, nil, "")
	}
	status, message := mutate(ctx, call, current)
	if status != http.StatusOK {
		respondErr(w, status, message)
		return
	}
	respondOK(w, map[string]any{"status": "ok"})
}

func (s *Server) handleChzzkPartyDonationEligibleGet(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	channel := query.Get("channelId")
	partyNo, err := strconv.ParseInt(query.Get("partyNo"), 10, 64)
	if err != nil || partyNo <= 0 || !channelIdRegex.MatchString(channel) {
		respondErr(w, http.StatusBadRequest, "파티를 확인할 수 없습니다.")
		return
	}
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	if channel != cid {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	request, current := s.partySession(cid)
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	if !current() {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	base := fmt.Sprintf("/manage/v1/channels/%s", cid)
	status, body, err := request(ctx, http.MethodGet, base+"/party", nil, "")
	var state party.PartyState
	if err != nil || status != http.StatusOK || json.Unmarshal(body, &state) != nil {
		respondErr(w, http.StatusBadGateway, "파티 정보를 불러오지 못했습니다.")
		return
	}
	if !current() || !state.ActiveHost(cid, partyNo) {
		respondErr(w, http.StatusConflict, "같은 파티의 방장인지 확인할 수 없습니다.")
		return
	}

	path := fmt.Sprintf("%s/parties/%d/donation/available-members", base, partyNo)
	status, body, err = request(ctx, http.MethodGet, path, nil, "")
	var eligibility struct {
		Content party.PartyEligibility `json:"content"`
	}
	if !current() {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(body, &eligibility) != nil || eligibility.Content.Members == nil {
		respondErr(w, http.StatusBadGateway, "후원 참여 가능 목록을 불러오지 못했습니다.")
		return
	}
	members, ok := state.EligibleMembers(eligibility.Content, channelIdRegex.MatchString)
	if !ok {
		respondErr(w, http.StatusConflict, "파티 참여자가 변경됐습니다. 다시 확인해 주세요.")
		return
	}
	respondOK(w, map[string]any{"channelId": cid, "partyNo": partyNo, "members": members})
}

func (s *Server) handleChzzkRemotePartyExcludePost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChannelID      string `json:"channelId"`
		GuestChannelID string `json:"guestChannelId"`
		PartyNo        int64  `json:"partyNo"`
		MemberNo       int64  `json:"memberNo"`
		Status         string `json:"status"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	state := strings.TrimSpace(req.Status)
	if req.PartyNo <= 0 || req.MemberNo <= 0 || state == "" || req.ChannelID == req.GuestChannelID ||
		!channelIdRegex.MatchString(req.ChannelID) || !channelIdRegex.MatchString(req.GuestChannelID) {
		respondErr(w, http.StatusBadRequest, "제외할 게스트를 확인할 수 없습니다.")
		return
	}
	if !strings.EqualFold(state, "WAITING") {
		respondErr(w, http.StatusConflict, "파티 시작 전에만 게스트를 제외할 수 있습니다.")
		return
	}
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	if cid != req.ChannelID {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	s.runPartyMutation(w, r, cid, func(ctx context.Context, call partyCall, current func() bool) (int, string) {
		path := fmt.Sprintf("/manage/v1/channels/%s/party", cid)
		owned := func(party *party.PartyState) bool {
			return party.HostedBy(cid, req.PartyNo) && strings.EqualFold(strings.TrimSpace(party.Content.Info.Status), state)
		}

		if !current() {
			return http.StatusConflict, "선택한 계정이 바뀌었습니다."
		}
		before := readParty(ctx, call, path)
		if !current() || !owned(before) {
			return http.StatusConflict, "같은 파티의 방장인지 확인할 수 없습니다."
		}
		found := false
		for _, guest := range before.Content.Info.Guests {
			if guest.PartyMemberNo == req.MemberNo && guest.ChannelID == req.GuestChannelID {
				found = true
				break
			}
		}
		if !found {
			return http.StatusConflict, "게스트가 이미 나갔거나 멤버가 바뀌었습니다."
		}

		exclude := fmt.Sprintf("/manage/v1/channels/%s/parties/%d/members/%d/exclude", cid, req.PartyNo, req.MemberNo)
		code, body, err := call(ctx, http.MethodPost, exclude)
		if err != nil {
			return http.StatusBadGateway, "제외 결과를 확인하지 못했습니다. 멤버 목록을 확인해 주세요."
		}
		if code < 200 || code >= 300 {
			core.LogWarn("[Party] 게스트 제외 실패 (channel=%s, partyNo=%d, memberNo=%d, status=%d)", cid, req.PartyNo, req.MemberNo, code)
			return http.StatusBadGateway, extractChzzkMessage(body, "치지직에서 게스트를 제외하지 못했습니다.")
		}
		after := readParty(ctx, call, path)
		if !current() || !owned(after) {
			return http.StatusBadGateway, "제외 후 같은 파티의 멤버 목록을 확인하지 못했습니다."
		}
		info := after.Content.Info
		if info.MemberCount < 1 || info.MemberCount != len(info.Guests)+1 {
			return http.StatusBadGateway, "제외 후 멤버 목록이 아직 갱신되지 않았습니다."
		}
		for _, guest := range info.Guests {
			if guest.PartyMemberNo == req.MemberNo || guest.ChannelID == req.GuestChannelID {
				return http.StatusBadGateway, "게스트가 멤버 목록에 남아 있습니다."
			}
		}
		core.LogInfo("[Party] 게스트 제외 완료 (channel=%s, partyNo=%d, memberNo=%d)", cid, req.PartyNo, req.MemberNo)
		return http.StatusOK, ""
	})
}

func readPartyName(w http.ResponseWriter, r *http.Request, emptyMessage string) (string, bool) {
	var req struct {
		PartyName string `json:"partyName"`
	}
	if !bindJSON(w, r, &req) {
		return "", false
	}
	name := strings.TrimSpace(req.PartyName)
	if name == "" {
		respondErr(w, http.StatusBadRequest, emptyMessage)
		return "", false
	}

	return name, true
}

func (s *Server) handleChzzkPartyNameAction(w http.ResponseWriter, r *http.Request, method, pathSuffix, emptyMsg, failMsg string) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	name, ok := readPartyName(w, r, emptyMsg)
	if !ok {
		return
	}
	path := fmt.Sprintf("/manage/v1/channels/%s%s?partyName=%s", cid, pathSuffix, url.QueryEscape(name))
	if _, ok := s.callChzzkCheckedCtx(r.Context(), w, method, path, []byte("{}"), failMsg); !ok {
		return
	}
	respondOK(w, map[string]any{"status": "ok", "partyName": name})
}

func (s *Server) handleChzzkRemotePartyCreatePost(w http.ResponseWriter, r *http.Request) {
	s.handleChzzkPartyNameAction(w, r, "POST", "/party", "파티명을 입력해 주세요.", "파티 생성 실패")
}

func (s *Server) handleChzzkRemotePartyNamePut(w http.ResponseWriter, r *http.Request) {
	s.handleChzzkPartyNameAction(w, r, "PUT", "/party/name", "변경할 파티명을 입력해 주세요.", "파티명 변경 실패")
}

func (s *Server) handleChzzkRemotePartyTokenPatch(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	partyNo, convErr := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("partyNo")), 10, 64)
	if convErr != nil || partyNo <= 0 {
		respondErr(w, http.StatusBadRequest, "유효한 파티 번호가 필요합니다.")
		return
	}

	path := fmt.Sprintf("/manage/v1/channels/%s/parties/%d/invitation/token", cid, partyNo)
	data, ok := s.callChzzkCheckedCtx(r.Context(), w, http.MethodPatch, path, []byte("{}"), "초대 링크 처리 실패")
	if !ok {
		return
	}

	token := extractInviteTokenFromContent(data)
	inviteURL := ""
	if token != "" {
		inviteURL = "https://studio.chzzk.naver.com/party-invite/" + token
	}
	respondOK(w, map[string]any{"token": token, "inviteUrl": inviteURL})
}

func (s *Server) handleChzzkRemotePartyJoinPost(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	token := strings.TrimSpace(req.Token)
	if !partyTokenRegex.MatchString(token) {
		respondErr(w, http.StatusBadRequest, "유효한 파티 초대 코드가 아닙니다.")
		return
	}

	partyTitle := ""
	sumPath := fmt.Sprintf("/manage/v1/channels/%s/party/invitation/%s/summary", cid, url.PathEscape(token))
	if sStatus, sData, sErr := s.callChzzkCtx(r.Context(), "GET", sumPath, nil, true); sErr == nil && sStatus == http.StatusOK {
		var sum struct {
			Content struct {
				PartyName string `json:"partyName"`
				PartyInfo *struct {
					PartyName string `json:"partyName"`
				} `json:"partyInfo"`
			} `json:"content"`
		}
		if json.Unmarshal(sData, &sum) == nil {
			if sum.Content.PartyInfo != nil && sum.Content.PartyInfo.PartyName != "" {
				partyTitle = sum.Content.PartyInfo.PartyName
			} else {
				partyTitle = sum.Content.PartyName
			}
		}
	}

	acceptPath := fmt.Sprintf("/manage/v1/channels/%s/party/invitation/%s/accept", cid, url.PathEscape(token))
	if _, ok := s.callChzzkCheckedCtx(r.Context(), w, "POST", acceptPath, []byte("{}"), "파티 합류 실패"); !ok {
		return
	}
	respondOK(w, map[string]any{"status": "ok", "partyName": partyTitle})
}

func (s *Server) handleChzzkRemotePartyLeavePost(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.captureDisplayedChannel(w, r)
	if request == nil {
		return
	}
	var req struct {
		PartyNo int64 `json:"partyNo"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if req.PartyNo <= 0 {
		respondErr(w, http.StatusBadRequest, "유효한 파티 번호가 필요합니다.")
		return
	}

	path := fmt.Sprintf("/manage/v1/channels/%s/parties/%d/member/leave", cid, req.PartyNo)
	if !requireCurrentChannelSession(w, current) {
		return
	}
	status, data, err := request(r.Context(), http.MethodPost, path, strings.NewReader("{}"), "application/json")
	if !requireCurrentChannelSession(w, current) {
		return
	}
	if err != nil || status < 200 || status >= 300 {
		respondErr(w, http.StatusBadGateway, extractChzzkMessage(data, "파티 퇴장 실패"))
		return
	}
	respondOK(w, map[string]any{"status": "ok"})
}

func (s *Server) handleChzzkRemotePartyEndPost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChannelID string `json:"channelId"`
		PartyNo   int64  `json:"partyNo"`
		Status    string `json:"status"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	st := strings.ToUpper(strings.TrimSpace(req.Status))
	if req.PartyNo <= 0 || st == "" || !channelIdRegex.MatchString(req.ChannelID) {
		respondErr(w, http.StatusBadRequest, "종료할 파티 정보를 확인할 수 없습니다.")
		return
	}
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	if cid != req.ChannelID {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	release, ok := party.BeginPartyMutation(cid)
	if !ok {
		respondErr(w, http.StatusConflict, "다른 파티 요청을 처리 중입니다.")
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	request, current := s.partySession(cid)
	call := func(ctx context.Context, method, path string) (int, []byte, error) {
		return request(ctx, method, path, nil, "")
	}
	if !current() {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	before := readParty(ctx, call, fmt.Sprintf("/manage/v1/channels/%s/party", cid))
	if !current() || before == nil || !before.HostedBy(cid, req.PartyNo) ||
		!strings.EqualFold(strings.TrimSpace(before.Content.Info.Status), st) {
		core.LogWarn("[Party] 파티 종료 대상 검증 실패 (channel=%s, partyNo=%d, reqStatus=%s)", cid, req.PartyNo, st)
		respondErr(w, http.StatusConflict, "종료할 파티 상태가 바뀌었습니다. 새로고침 후 다시 시도해 주세요.")
		return
	}

	if st == "WAITING" {
		renewPath := fmt.Sprintf("/manage/v1/channels/%s/party/renew", cid)
		status, data, callErr := request(ctx, http.MethodPost, renewPath, strings.NewReader("{}"), "application/json")
		if callErr != nil || status != http.StatusOK {
			core.LogWarn("[Party] 대기 파티 취소 실패 (channel=%s, partyNo=%d, status=%d, err=%v)", cid, req.PartyNo, status, callErr)
			if callErr != nil {
				respondErr(w, http.StatusBadGateway, "파티 종료 실패")
				return
			}
			respondErr(w, status, extractChzzkMessage(data, "파티 종료 실패"))
			return
		}
		core.LogInfo("[Party] 대기 파티 취소 완료 (channel=%s, partyNo=%d, method=renew)", cid, req.PartyNo)
		respondOK(w, map[string]any{"status": "ok", "method": "renew"})
		return
	}

	donation := party.NewPartyDonationScope(ctx, cid, req.PartyNo, current, channelIdRegex.MatchString, request)
	if failure := donation.CheckPartyEnd(); failure != nil {
		writePartyDonationResponse(w, nil, failure)
		return
	}
	finishPath := fmt.Sprintf("/manage/v1/channels/%s/party/finish", cid)
	status, data, callErr := request(ctx, http.MethodPut, finishPath, strings.NewReader("{}"), "application/json")
	if callErr != nil {
		core.LogWarn("[Party] 진행 중 파티 종료 통신 실패 (channel=%s, partyNo=%d, err=%v)", cid, req.PartyNo, callErr)
		respondErr(w, http.StatusBadGateway, "파티 종료 실패")
		return
	}
	if status == http.StatusOK {
		core.LogInfo("[Party] 진행 중 파티 종료 완료 (channel=%s, partyNo=%d, method=finish)", cid, req.PartyNo)
		respondOK(w, map[string]any{"status": "ok", "method": "finish"})
		return
	}
	core.LogWarn("[Party] 진행 중 파티 종료 실패 (channel=%s, partyNo=%d, status=%d)", cid, req.PartyNo, status)
	respondErr(w, status, extractChzzkMessage(data, "파티 종료 실패"))
}
