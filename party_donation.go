package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"chzzk-dock/core"
)

const (
	partyDonationOff       = "OFF"
	partyDonationRunning   = "IN_PROGRESS"
	partyDonationEmpty     = "IN_PROGRESS_EMPTY_DONATION"
	partyDonationReview    = "DISTRIBUTION_REQUIRED"
	partyDonationConfirmed = "DISTRIBUTION_CONFIRMED"
)

type partyDonationStatus struct {
	State         string `json:"donationDisplayStatus"`
	SettingNo     int64  `json:"partyDonationSettingNo"`
	Mode          string `json:"mode"`
	Distribution  string `json:"distributionMode"`
	Total         *int64 `json:"totalDonationAmount"`
	StartLocked   bool   `json:"startLocked"`
	FinishLocked  bool   `json:"finishLocked"`
	ConfirmLocked bool   `json:"confirmLocked"`
}

func (s partyDonationStatus) running() bool {
	return s.State == partyDonationRunning || s.State == partyDonationEmpty
}

type partyDonationScope struct {
	ctx     context.Context
	cancel  context.CancelFunc
	channel string
	partyNo int64
	config  core.Config
	client  http.Client
}

func openPartyDonationScope(w http.ResponseWriter, r *http.Request, channel string, partyNo int64) (*partyDonationScope, bool) {
	if partyNo <= 0 || !channelIdRegex.MatchString(channel) {
		respondErr(w, http.StatusBadRequest, "파티 정보를 확인할 수 없습니다.")
		return nil, false
	}
	cid, ok := requireChannelID(w, r)
	if !ok {
		return nil, false
	}
	if cid != channel {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return nil, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
	scope := &partyDonationScope{ctx: ctx, cancel: cancel, channel: cid, partyNo: partyNo, config: core.LoadConfig(), client: *httpClient}
	scope.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return scope, true
}

func (s *partyDonationScope) current() bool {
	cfg := core.LoadConfig()
	return s.ctx.Err() == nil && GetCachedActiveChannelId() == s.channel &&
		s.config.NidAut != "" && s.config.NidSes != "" && cfg.NidAut == s.config.NidAut && cfg.NidSes == s.config.NidSes
}

func (s *partyDonationScope) channelPath() string {
	return "/manage/v1/channels/" + s.channel
}

func (s *partyDonationScope) donationPath(suffix string) string {
	return fmt.Sprintf("%s/parties/%d/donation/%s", s.channelPath(), s.partyNo, suffix)
}

func (s *partyDonationScope) call(method, path string, payload any, content any) error {
	if !s.current() {
		return fmt.Errorf("선택한 계정이 바뀌었거나 요청 시간이 지났습니다")
	}
	var body io.Reader
	contentType := ""
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("후원 설정을 읽을 수 없습니다")
		}
		body = bytes.NewReader(data)
		contentType = "application/json"
	}
	status, data, err := doChzzkRequestWithConfig(s.ctx, &s.client, method, chzzkApiBaseURL+path, body, contentType, &s.config)
	if err != nil || status < 200 || status >= 300 || !s.current() {
		return fmt.Errorf("치지직 응답을 확인하지 못했습니다")
	}
	if content == nil {
		return nil
	}
	var envelope struct {
		Code    int             `json:"code"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(data, &envelope) != nil || envelope.Code != http.StatusOK ||
		len(envelope.Content) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Content), []byte("null")) {
		return fmt.Errorf("치지직 응답의 상태를 확인하지 못했습니다")
	}
	if content != nil && json.Unmarshal(envelope.Content, content) != nil {
		return fmt.Errorf("치지직 응답을 읽지 못했습니다")
	}
	return nil
}

func (s *partyDonationScope) activeHost() (*chzzkPartyState, error) {
	var party chzzkPartyState
	var reply json.RawMessage
	if err := s.call(http.MethodGet, s.channelPath()+"/party", nil, &reply); err != nil {
		return nil, err
	}
	data, _ := json.Marshal(map[string]json.RawMessage{"content": reply})
	if json.Unmarshal(data, &party) != nil {
		return nil, fmt.Errorf("파티 정보를 불러오지 못했습니다")
	}
	info := party.Content.Info
	if !party.Content.Participating || info == nil || info.Host == nil || info.Host.ChannelID != s.channel ||
		info.PartyNo != s.partyNo || strings.TrimSpace(info.Status) == "" || strings.EqualFold(strings.TrimSpace(info.Status), "WAITING") {
		return nil, fmt.Errorf("현재 진행 중인 파티의 호스트인지 확인할 수 없습니다")
	}
	return &party, nil
}

func (s *partyDonationScope) status(withTotal bool) (partyDonationStatus, error) {
	var status partyDonationStatus
	if err := s.call(http.MethodGet, s.donationPath("status"), nil, &status); err != nil {
		return status, err
	}
	switch status.State {
	case partyDonationOff:
	case partyDonationRunning, partyDonationEmpty, partyDonationReview, partyDonationConfirmed:
		if status.SettingNo <= 0 {
			return status, fmt.Errorf("후원 설정 번호를 확인하지 못했습니다")
		}
	default:
		return status, fmt.Errorf("후원 상태를 확인하지 못했습니다")
	}
	status.StartLocked = core.PartyDonationDispatched("start", s.channel, s.partyNo, 0)
	if status.SettingNo > 0 {
		status.FinishLocked = core.PartyDonationDispatched("finish", s.channel, s.partyNo, status.SettingNo)
		status.ConfirmLocked = core.PartyDonationDispatched("confirm", s.channel, s.partyNo, status.SettingNo)
	}
	if withTotal && status.running() {
		var settings struct {
			SettingNo int64  `json:"partyDonationSettingNo"`
			Total     *int64 `json:"totalDonationAmount"`
		}
		if s.call(http.MethodGet, s.donationPath("setting"), nil, &settings) == nil &&
			(settings.SettingNo == 0 || settings.SettingNo == status.SettingNo) && settings.Total != nil && *settings.Total >= 0 {
			status.Total = settings.Total
		} else {
			status.Total = nil
		}
	}
	return status, nil
}

func (s *partyDonationScope) eligible(party *chzzkPartyState) ([]int64, error) {
	var available struct {
		Members []chzzkPartyMemberRaw `json:"availablePartyMemberList"`
	}
	if err := s.call(http.MethodGet, s.donationPath("available-members"), nil, &available); err != nil {
		return nil, err
	}
	info := party.Content.Info
	expected := map[string]int64{s.channel: info.Host.PartyMemberNo}
	for _, guest := range info.Guests {
		expected[guest.ChannelID] = guest.PartyMemberNo
	}
	host := false
	seen := make(map[int64]bool, len(available.Members))
	seenChannels := make(map[string]bool, len(available.Members))
	numbers := make([]int64, 0, len(available.Members))
	for _, member := range available.Members {
		isHost := member.ChannelID == s.channel
		if member.PartyMemberNo <= 0 || !channelIdRegex.MatchString(member.ChannelID) ||
			expected[member.ChannelID] != member.PartyMemberNo || seen[member.PartyMemberNo] || seenChannels[member.ChannelID] ||
			(isHost && member.Type != "HOST") || (!isHost && member.Type != "GUEST") {
			return nil, fmt.Errorf("참여 가능 목록이 바뀌었습니다. 다시 확인해 주세요")
		}
		host = host || isHost
		numbers = append(numbers, member.PartyMemberNo)
		seen[member.PartyMemberNo] = true
		seenChannels[member.ChannelID] = true
	}
	if !host || len(numbers) < 2 {
		return nil, fmt.Errorf("수익 창출이 가능한 호스트와 게스트가 1명씩 필요합니다")
	}
	return numbers, nil
}

type partyDonationTeam struct {
	Name           string  `json:"name"`
	PartyMemberNos []int64 `json:"partyMemberNos"`
}

type partyDonationRank struct {
	Rank     int    `json:"rank"`
	RankName string `json:"rankName"`
	Rate     int    `json:"rate"`
}

type partyDonationStart struct {
	Mode         string              `json:"mode"`
	Distribution string              `json:"distributionMode"`
	Minimum      int                 `json:"minAmount"`
	Message      int                 `json:"minMessageAmount"`
	Fee          int                 `json:"hostRewardRate"`
	MemberNos    []int64             `json:"partyMemberNoList"`
	Teams        []partyDonationTeam `json:"partyDonationTeamInfoList"`
	Ranks        []partyDonationRank `json:"partyDonationDistributionInfoList"`
}

func partyDonationNameValid(name string) bool {
	return len(utf16.Encode([]rune(name))) <= 10
}

func (input *partyDonationStart) validate(eligible []int64) error {
	if input.Minimum < 1000 || input.Minimum > 3000000 || input.Message < input.Minimum || input.Message > 3000000 ||
		(input.Fee != 0 && input.Fee != 10) {
		return fmt.Errorf("후원 금액 또는 수고비 설정을 확인해 주세요")
	}
	if len(input.MemberNos) != len(eligible) || len(eligible) < 2 {
		return fmt.Errorf("참여 가능 목록이 바뀌었습니다. 다시 확인해 주세요")
	}
	remaining := make(map[int64]bool, len(eligible))
	for _, no := range eligible {
		remaining[no] = true
	}
	for _, no := range input.MemberNos {
		if !remaining[no] {
			return fmt.Errorf("참여 가능 목록이 바뀌었습니다. 다시 확인해 주세요")
		}
		delete(remaining, no)
	}
	input.MemberNos = eligible
	count := len(eligible)
	switch input.Mode {
	case "SOLO_PLAY":
		if len(input.Teams) != 0 {
			return fmt.Errorf("개인 방식에는 팀을 지정할 수 없습니다")
		}
		input.Teams = []partyDonationTeam{}
	case "TEAM_PLAY":
		count = len(input.Teams)
		if count < 2 || count > 10 || count > len(eligible) {
			return fmt.Errorf("팀 수를 확인해 주세요")
		}
		for _, no := range eligible {
			remaining[no] = true
		}
		names := make(map[string]bool, count)
		for i := range input.Teams {
			team := &input.Teams[i]
			team.Name = strings.TrimSpace(team.Name)
			if team.Name == "" || !partyDonationNameValid(team.Name) || names[team.Name] || len(team.PartyMemberNos) == 0 {
				return fmt.Errorf("모든 팀의 이름과 참여자를 확인해 주세요")
			}
			names[team.Name] = true
			for _, no := range team.PartyMemberNos {
				if !remaining[no] {
					return fmt.Errorf("참여자는 한 팀에만 속할 수 있습니다")
				}
				delete(remaining, no)
			}
		}
		if len(remaining) > 0 {
			return fmt.Errorf("모든 참여자를 팀에 배정해 주세요")
		}
	default:
		return fmt.Errorf("개인 또는 팀 방식을 확인해 주세요")
	}
	switch input.Distribution {
	case "SAME_FOR_ALL":
		if len(input.Ranks) != 0 {
			return fmt.Errorf("균등 분배에서는 순위별 비율을 지정하지 않습니다")
		}
		input.Ranks = []partyDonationRank{}
	case "ALL_IN":
		if len(input.Ranks) != 1 || input.Ranks[0].Rank != 1 || input.Ranks[0].Rate != 1000 ||
			!partyDonationNameValid(input.Ranks[0].RankName) {
			return fmt.Errorf("몰아주기 분배를 확인해 주세요")
		}
	case "FREE":
		if len(input.Ranks) != count {
			return fmt.Errorf("각 순위의 분배 비율을 입력해 주세요")
		}
		total := 0
		for index, rank := range input.Ranks {
			if rank.Rank != index+1 || rank.Rate < 0 || rank.Rate > 1000 || !partyDonationNameValid(rank.RankName) {
				return fmt.Errorf("순위 또는 분배 비율을 확인해 주세요")
			}
			total += rank.Rate
		}
		if total != 1000 {
			return fmt.Errorf("분배 비율 합계가 100%%여야 합니다")
		}
	default:
		return fmt.Errorf("분배 방식을 확인해 주세요")
	}
	return nil
}

func handleNativePartyDonationStatus(w http.ResponseWriter, r *http.Request) {
	partyNo, _ := strconv.ParseInt(r.URL.Query().Get("partyNo"), 10, 64)
	scope, ok := openPartyDonationScope(w, r, r.URL.Query().Get("channelId"), partyNo)
	if !ok {
		return
	}
	defer scope.cancel()
	if _, err := scope.activeHost(); err != nil {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	status, err := scope.status(true)
	if err != nil || !scope.current() {
		respondErr(w, http.StatusBadGateway, "파티 후원 상태를 확인하지 못했습니다.")
		return
	}
	respondOK(w, status)
}

func handleNativePartyDonationStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel  string             `json:"channelId"`
		PartyNo  int64              `json:"partyNo"`
		Settings partyDonationStart `json:"settings"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	scope, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer scope.cancel()
	if _, busy := partyMutationsInFlight.LoadOrStore(scope.channel, struct{}{}); busy {
		respondErr(w, http.StatusConflict, "다른 파티 요청을 처리 중입니다.")
		return
	}
	defer partyMutationsInFlight.Delete(scope.channel)
	party, err := scope.activeHost()
	if err != nil {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	before, err := scope.status(false)
	if err != nil || before.State != partyDonationOff || before.StartLocked {
		respondErr(w, http.StatusConflict, "현재 후원 상태에서는 시작할 수 없습니다. 상태를 확인해 주세요.")
		return
	}
	eligible, err := scope.eligible(party)
	if err != nil {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	if err := req.Settings.validate(eligible); err != nil {
		respondErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := core.ReservePartyDonationDispatch("start", scope.channel, scope.partyNo, 0); err != nil {
		respondErr(w, http.StatusConflict, "이미 요청했거나 요청 기록을 저장할 수 없어 시작할 수 없습니다.")
		return
	}
	var started struct {
		PartyNo   int64 `json:"partyNo"`
		SettingNo int64 `json:"partyDonationSettingNo"`
	}
	if scope.call(http.MethodPost, scope.donationPath("start"), &req.Settings, &started) != nil ||
		started.PartyNo != req.PartyNo || started.SettingNo <= 0 || started.SettingNo == before.SettingNo {
		respondErr(w, http.StatusBadGateway, "시작 여부를 확인하지 못했습니다. 다시 누르기 전에 후원 상태를 확인해 주세요.")
		return
	}
	after, err := scope.status(true)
	if err != nil || !after.running() || after.SettingNo != started.SettingNo {
		respondErr(w, http.StatusBadGateway, "시작 응답을 받았지만 진행 상태를 확인하지 못했습니다.")
		return
	}
	if _, err := scope.activeHost(); err != nil || !scope.current() {
		respondErr(w, http.StatusConflict, "같은 파티의 후원 진행 상태를 확인할 수 없습니다.")
		return
	}
	core.ClearConfirmedPartyDonationStart(scope.channel, scope.partyNo)
	after.StartLocked = core.PartyDonationDispatched("start", scope.channel, scope.partyNo, 0)
	respondOK(w, after)
}

func handleNativePartyDonationFinish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel   string `json:"channelId"`
		PartyNo   int64  `json:"partyNo"`
		SettingNo int64  `json:"partyDonationSettingNo"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if req.SettingNo <= 0 {
		respondErr(w, http.StatusBadRequest, "종료할 파티 후원을 확인할 수 없습니다.")
		return
	}
	scope, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer scope.cancel()
	if _, busy := partyMutationsInFlight.LoadOrStore(scope.channel, struct{}{}); busy {
		respondErr(w, http.StatusConflict, "다른 파티 요청을 처리 중입니다.")
		return
	}
	defer partyMutationsInFlight.Delete(scope.channel)
	if _, err := scope.activeHost(); err != nil {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	before, err := scope.status(false)
	if err != nil || !before.running() || before.SettingNo != req.SettingNo || before.FinishLocked {
		respondErr(w, http.StatusConflict, "종료할 파티 후원 상태가 바뀌었습니다.")
		return
	}
	if err := core.ReservePartyDonationDispatch("finish", scope.channel, scope.partyNo, req.SettingNo); err != nil {
		respondErr(w, http.StatusConflict, "이미 요청했거나 요청 기록을 저장할 수 없어 종료할 수 없습니다.")
		return
	}
	var finished struct {
		Previous  string `json:"previousDonationDisplayStatus"`
		SettingNo int64  `json:"partyDonationSettingNo"`
	}
	if scope.call(http.MethodPost, scope.donationPath("finish"), map[string]int64{"partyDonationSettingNo": req.SettingNo}, &finished) != nil ||
		finished.SettingNo != req.SettingNo ||
		(finished.Previous != partyDonationEmpty && finished.Previous != partyDonationRunning) {
		respondErr(w, http.StatusBadGateway, "후원 종료 결과를 확인하지 못했습니다. 다시 누르기 전에 상태를 확인해 주세요.")
		return
	}
	after, err := scope.status(false)
	if err != nil || finished.Previous == partyDonationEmpty && after.State != partyDonationOff ||
		finished.Previous == partyDonationRunning && (after.State != partyDonationReview || after.SettingNo != req.SettingNo) {
		respondErr(w, http.StatusBadGateway, "종료 응답을 받았지만 후원 상태 전환을 확인하지 못했습니다.")
		return
	}
	if _, err := scope.activeHost(); err != nil || !scope.current() {
		respondErr(w, http.StatusConflict, "같은 파티의 후원 종료를 확인할 수 없습니다.")
		return
	}
	respondOK(w, after)
}
