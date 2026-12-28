package party

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf16"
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
	CanStart      bool   `json:"canStart"`
	PartyEndBlock string `json:"partyEndBlock"`
}

func (s partyDonationStatus) canStart() bool {
	return !s.StartLocked && (s.State == partyDonationOff || s.State == partyDonationConfirmed)
}

func (s partyDonationStatus) partyEndBlock() string {
	switch s.State {
	case partyDonationOff, partyDonationConfirmed:
		return ""
	case partyDonationReview:
		return "distribution_required"
	default:
		return "donation_end_required"
	}
}

func (s *partyDonationStatus) applyControls() {
	s.CanStart = s.canStart()
	s.PartyEndBlock = s.partyEndBlock()
}

func (s partyDonationStatus) running() bool {
	return s.State == partyDonationRunning || s.State == partyDonationEmpty
}

type PartyDonationScope struct {
	ctx          context.Context
	channel      string
	partyNo      int64
	isCurrent    func() bool
	validChannel func(string) bool
	request      PartyRequest
}

func NewPartyDonationScope(ctx context.Context, channel string, partyNo int64, isCurrent func() bool, validChannel func(string) bool, request PartyRequest) *PartyDonationScope {
	return &PartyDonationScope{ctx: ctx, channel: channel, partyNo: partyNo, isCurrent: isCurrent, validChannel: validChannel, request: request}
}

func (s *PartyDonationScope) current() bool {
	return s.ctx.Err() == nil && s.isCurrent()
}

type PartyDonationErrorKind uint8

const (
	PartyDonationInvalid PartyDonationErrorKind = iota
	PartyDonationConflict
	PartyDonationUpstream
)

type PartyDonationError struct {
	Kind    PartyDonationErrorKind
	Message string
}

func (s *PartyDonationScope) channelPath() string {
	return "/manage/v1/channels/" + s.channel
}

func (s *PartyDonationScope) donationPath(suffix string) string {
	return fmt.Sprintf("%s/parties/%d/donation/%s", s.channelPath(), s.partyNo, suffix)
}

func (s *PartyDonationScope) call(method, path string, payload any, content any) error {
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
	status, data, err := s.request(s.ctx, method, path, body, contentType)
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
	if json.Unmarshal(envelope.Content, content) != nil {
		return fmt.Errorf("치지직 응답을 읽지 못했습니다")
	}
	return nil
}

func (s *PartyDonationScope) activeHost() (*PartyState, error) {
	var party PartyState
	if err := s.call(http.MethodGet, s.channelPath()+"/party", nil, &party.Content); err != nil {
		return nil, err
	}
	if !party.ActiveHost(s.channel, s.partyNo) {
		return nil, fmt.Errorf("현재 진행 중인 파티의 호스트인지 확인할 수 없습니다")
	}
	return &party, nil
}

func (s *PartyDonationScope) status(withTotal bool) (partyDonationStatus, error) {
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
	status.StartLocked = partyDonationDispatched("start", s.channel, s.partyNo, 0)
	if status.SettingNo > 0 {
		status.FinishLocked = partyDonationDispatched("finish", s.channel, s.partyNo, status.SettingNo)
		status.ConfirmLocked = partyDonationDispatched("confirm", s.channel, s.partyNo, status.SettingNo)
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
	status.applyControls()
	return status, nil
}

func (s *PartyDonationScope) eligible(party *PartyState) ([]int64, error) {
	var available PartyEligibility
	if err := s.call(http.MethodGet, s.donationPath("available-members"), nil, &available); err != nil {
		return nil, err
	}
	members, ok := party.EligibleMembers(available, s.validChannel)
	if !ok {
		return nil, fmt.Errorf("참여 가능 목록이 바뀌었습니다. 다시 확인해 주세요")
	}
	host := false
	numbers := make([]int64, 0, len(members))
	for _, member := range members {
		host = host || member.IsHost
		numbers = append(numbers, member.PartyMemberNo)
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

type PartyDonationStart struct {
	Mode         string              `json:"mode"`
	Distribution string              `json:"distributionMode"`
	Minimum      int                 `json:"minAmount"`
	Message      int                 `json:"minMessageAmount"`
	Fee          int                 `json:"hostRewardRate"`
	MemberNos    []int64             `json:"partyMemberNoList"`
	Teams        []partyDonationTeam `json:"partyDonationTeamInfoList"`
	Ranks        []partyDonationRank `json:"partyDonationDistributionInfoList"`
	// AutoRemainder is local draft input only and is cleared before forwarding.
	AutoRemainder bool `json:"autoRemainder,omitempty"`
}

func partyDonationNameValid(name string) bool {
	return len(utf16.Encode([]rune(name))) <= 10
}

func (input *PartyDonationStart) validate(eligible []int64) error {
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
	if input.AutoRemainder && input.Distribution != "FREE" {
		return fmt.Errorf("직접 분배에서만 남은 비율을 자동으로 채울 수 있습니다")
	}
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
			if input.AutoRemainder && index == len(input.Ranks)-1 {
				if rank.Rate != 0 {
					return fmt.Errorf("마지막 순위의 비율은 자동으로 채웁니다")
				}
				rank.Rate = 1000 - total
				input.Ranks[index].Rate = rank.Rate
			}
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

func (scope *PartyDonationScope) Status() (partyDonationStatus, *PartyDonationError) {
	if _, err := scope.activeHost(); err != nil {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, err.Error()}
	}
	status, err := scope.status(true)
	if err != nil || !scope.current() {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationUpstream, "파티 후원 상태를 확인하지 못했습니다."}
	}
	return status, nil
}

func (scope *PartyDonationScope) CheckPartyEnd() *PartyDonationError {
	status, err := scope.status(false)
	if err != nil {
		return &PartyDonationError{PartyDonationUpstream, "파티 후원 상태를 확인하지 못했습니다. 다시 확인해 주세요."}
	}
	switch status.partyEndBlock() {
	case "":
		return nil
	case "distribution_required":
		return &PartyDonationError{PartyDonationConflict, "후원금 분배를 먼저 완료해 주세요."}
	default:
		return &PartyDonationError{PartyDonationConflict, "파티 후원을 먼저 종료해 주세요."}
	}
}

func (scope *PartyDonationScope) Start(settings PartyDonationStart) (partyDonationStatus, *PartyDonationError) {
	release, ok := BeginPartyMutation(scope.channel)
	if !ok {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, "다른 파티 요청을 처리 중입니다."}
	}
	defer release()
	party, err := scope.activeHost()
	if err != nil {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, err.Error()}
	}
	before, err := scope.status(false)
	if err != nil || !before.canStart() {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, "현재 후원 상태에서는 시작할 수 없습니다. 상태를 확인해 주세요."}
	}
	eligible, err := scope.eligible(party)
	if err != nil {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, err.Error()}
	}
	// Do not forward local draft fields to Studio.
	if err := settings.validate(eligible); err != nil {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationInvalid, err.Error()}
	}
	settings.AutoRemainder = false
	if err := reservePartyDonationDispatch("start", scope.channel, scope.partyNo, 0); err != nil {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, "이미 요청했거나 요청 기록을 저장할 수 없어 시작할 수 없습니다."}
	}
	var started struct {
		PartyNo   int64 `json:"partyNo"`
		SettingNo int64 `json:"partyDonationSettingNo"`
	}
	if scope.call(http.MethodPost, scope.donationPath("start"), &settings, &started) != nil ||
		started.PartyNo != scope.partyNo || started.SettingNo <= 0 || started.SettingNo == before.SettingNo {
		logWarn("[Party] 파티 후원 시작 응답 불명확 (channel=%s, partyNo=%d)", scope.channel, scope.partyNo)
		return partyDonationStatus{}, &PartyDonationError{PartyDonationUpstream, "시작 여부를 확인하지 못했습니다. 다시 누르기 전에 후원 상태를 확인해 주세요."}
	}
	after, err := scope.status(true)
	if err != nil || !after.running() || after.SettingNo != started.SettingNo {
		logWarn("[Party] 파티 후원 시작 후 상태 확인 실패 (channel=%s, partyNo=%d, settingNo=%d)", scope.channel, scope.partyNo, started.SettingNo)
		return partyDonationStatus{}, &PartyDonationError{PartyDonationUpstream, "시작 응답을 받았지만 진행 상태를 확인하지 못했습니다."}
	}
	if _, err := scope.activeHost(); err != nil || !scope.current() {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, "같은 파티의 후원 진행 상태를 확인할 수 없습니다."}
	}
	clearConfirmedPartyDonationStart(scope.channel, scope.partyNo)
	after.StartLocked = partyDonationDispatched("start", scope.channel, scope.partyNo, 0)
	after.applyControls()
	logInfo("[Party] 파티 후원 시작 완료 (channel=%s, partyNo=%d, settingNo=%d, mode=%s)", scope.channel, scope.partyNo, after.SettingNo, after.Mode)
	return after, nil
}

func (scope *PartyDonationScope) Finish(settingNo int64) (partyDonationStatus, *PartyDonationError) {
	release, ok := BeginPartyMutation(scope.channel)
	if !ok {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, "다른 파티 요청을 처리 중입니다."}
	}
	defer release()
	if _, err := scope.activeHost(); err != nil {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, err.Error()}
	}
	before, err := scope.status(false)
	if err != nil || !before.running() || before.SettingNo != settingNo || before.FinishLocked {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, "종료할 파티 후원 상태가 바뀌었습니다."}
	}
	if err := reservePartyDonationDispatch("finish", scope.channel, scope.partyNo, settingNo); err != nil {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, "이미 요청했거나 요청 기록을 저장할 수 없어 종료할 수 없습니다."}
	}
	var finished struct {
		Previous  string `json:"previousDonationDisplayStatus"`
		SettingNo int64  `json:"partyDonationSettingNo"`
	}
	if scope.call(http.MethodPost, scope.donationPath("finish"), map[string]int64{"partyDonationSettingNo": settingNo}, &finished) != nil ||
		finished.SettingNo != settingNo ||
		(finished.Previous != partyDonationEmpty && finished.Previous != partyDonationRunning) {
		logWarn("[Party] 파티 후원 종료 응답 불명확 (channel=%s, partyNo=%d, settingNo=%d)", scope.channel, scope.partyNo, settingNo)
		return partyDonationStatus{}, &PartyDonationError{PartyDonationUpstream, "후원 종료 결과를 확인하지 못했습니다. 다시 누르기 전에 상태를 확인해 주세요."}
	}
	after, err := scope.status(false)
	if err != nil || finished.Previous == partyDonationEmpty && after.State != partyDonationOff ||
		finished.Previous == partyDonationRunning && (after.State != partyDonationReview || after.SettingNo != settingNo) {
		logWarn("[Party] 파티 후원 종료 후 상태 전환 실패 (channel=%s, partyNo=%d, settingNo=%d)", scope.channel, scope.partyNo, settingNo)
		return partyDonationStatus{}, &PartyDonationError{PartyDonationUpstream, "종료 응답을 받았지만 후원 상태 전환을 확인하지 못했습니다."}
	}
	if _, err := scope.activeHost(); err != nil || !scope.current() {
		return partyDonationStatus{}, &PartyDonationError{PartyDonationConflict, "같은 파티의 후원 종료를 확인할 수 없습니다."}
	}
	logInfo("[Party] 파티 후원 종료 완료 (channel=%s, partyNo=%d, settingNo=%d, nextState=%s)", scope.channel, scope.partyNo, settingNo, after.State)
	return after, nil
}
