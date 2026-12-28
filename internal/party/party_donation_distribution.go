package party

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

type donationSlot struct {
	No     int64  `json:"partyDonationDistributionNo"`
	Rank   int    `json:"rank"`
	Name   string `json:"rankName"`
	Amount *int64 `json:"distributionAmount"`
}

type donationRecipient struct {
	No      int64  `json:"partyDonationParticipantNo"`
	Channel string `json:"channelId,omitempty"`
	Name    string `json:"channelName"`
	Amount  *int64 `json:"distributedAmount,omitempty"`
	Rank    int    `json:"rank,omitempty"`
}

type donationTeamRecipient struct {
	No        int64  `json:"partyDonationTeamNo"`
	SettingNo int64  `json:"partyDonationSettingNo"`
	Name      string `json:"name"`
}

type donationQuote struct {
	SettingNo    int64                   `json:"partyDonationSettingNo"`
	Mode         string                  `json:"mode"`
	Distribution string                  `json:"distributionMode"`
	Locked       bool                    `json:"confirmationLocked"`
	Total        *int64                  `json:"totalDonationAmount"`
	Fee          *int64                  `json:"hostRewardAmount"`
	Slots        []donationSlot          `json:"distributionInfoList"`
	Participants []donationRecipient     `json:"participantList"`
	Teams        []donationTeamRecipient `json:"teamList"`
}

type donationChoice struct {
	Rank int   `json:"rank"`
	No   int64 `json:"recipientNo"`
}

type PartyDonationDistributionRequest struct {
	Channel   string           `json:"channelId"`
	PartyNo   int64            `json:"partyNo"`
	SettingNo int64            `json:"partyDonationSettingNo"`
	Choices   []donationChoice `json:"choices"`
	Digest    string           `json:"digest"`
}

type donationPreviewRow struct {
	Rank         int                 `json:"rank"`
	Name         string              `json:"name"`
	Amount       *int64              `json:"amount"`
	Participants []donationRecipient `json:"participants,omitempty"`
}

type donationPreview struct {
	Total  *int64               `json:"totalDonationAmount"`
	Fee    *int64               `json:"hostRewardAmount"`
	Rows   []donationPreviewRow `json:"rows"`
	Digest string               `json:"digest"`
}

type donationResult struct {
	Total *int64 `json:"totalAmount"`
	Fee   *int64 `json:"hostRewardAmount"`
	Solo  struct {
		Participants []donationRecipient `json:"participantList"`
	} `json:"soloPlayResult"`
	Team struct {
		Teams []struct {
			Name         string              `json:"teamName"`
			Rank         int                 `json:"rank"`
			Participants []donationRecipient `json:"participantList"`
		} `json:"teamResultList"`
	} `json:"teamPlayResult"`
}

func (s *PartyDonationScope) distributionPath() string {
	return fmt.Sprintf("%s/parties/%d/party-donation/distribution", s.channelPath(), s.partyNo)
}

func (s *PartyDonationScope) distributionQuote(settingNo int64) (donationQuote, error) {
	var quote donationQuote
	if _, err := s.activeHost(); err != nil {
		return quote, err
	}
	status, err := s.status(false)
	if err != nil || status.State != partyDonationReview || status.SettingNo != settingNo ||
		(status.Mode != "SOLO_PLAY" && status.Mode != "TEAM_PLAY") ||
		(status.Distribution != "ALL_IN" && status.Distribution != "SAME_FOR_ALL" && status.Distribution != "FREE") {
		return quote, fmt.Errorf("같은 파티의 분배 상태를 확인하지 못했습니다")
	}
	if err := s.call(http.MethodGet, s.distributionPath(), nil, &quote); err != nil {
		return quote, err
	}
	if quote.SettingNo != settingNo || quote.Total == nil || *quote.Total <= 0 ||
		quote.Fee == nil || *quote.Fee < 0 || *quote.Fee > *quote.Total || len(quote.Slots) == 0 {
		return quote, fmt.Errorf("치지직의 분배 견적을 확인하지 못했습니다")
	}
	quote.Mode, quote.Distribution = status.Mode, status.Distribution
	quote.Locked = status.ConfirmLocked
	sort.Slice(quote.Slots, func(i, j int) bool { return quote.Slots[i].Rank < quote.Slots[j].Rank })
	seenSlots := make(map[int64]bool, len(quote.Slots))
	for i, slot := range quote.Slots {
		if slot.Rank != i+1 || slot.Amount == nil || *slot.Amount < 0 ||
			(quote.Mode == "TEAM_PLAY" && (slot.No <= 0 || seenSlots[slot.No])) {
			return quote, fmt.Errorf("순위별 금액을 확인하지 못했습니다")
		}
		seenSlots[slot.No] = true
	}
	if quote.Mode == "SOLO_PLAY" {
		var response struct {
			Participants []donationRecipient `json:"participantList"`
		}
		if err := s.call(http.MethodGet, s.donationPath("participants"), nil, &response); err != nil {
			return quote, err
		}
		seen := make(map[int64]bool, len(response.Participants))
		for _, person := range response.Participants {
			if person.No <= 0 || seen[person.No] {
				return quote, fmt.Errorf("후원 참여자 번호를 확인하지 못했습니다")
			}
			seen[person.No] = true
		}
		quote.Participants = response.Participants
		if len(quote.Participants) < len(quote.Slots) {
			// Studio assigns only the available participants in solo equal mode.
			if quote.Distribution != "SAME_FOR_ALL" || len(quote.Participants) == 0 {
				return quote, fmt.Errorf("분배 순위에 배정할 참여자가 부족합니다")
			}
			quote.Slots = quote.Slots[:len(quote.Participants)]
		}
	} else {
		var response struct {
			Teams []donationTeamRecipient `json:"teamList"`
		}
		if err := s.call(http.MethodGet, s.donationPath("teams"), nil, &response); err != nil {
			return quote, err
		}
		seen := make(map[int64]bool, len(response.Teams))
		for _, team := range response.Teams {
			if team.No <= 0 || seen[team.No] || team.SettingNo != settingNo {
				return quote, fmt.Errorf("팀 번호를 확인하지 못했습니다")
			}
			seen[team.No] = true
		}
		quote.Teams = response.Teams
		if len(quote.Teams) < len(quote.Slots) {
			return quote, fmt.Errorf("분배 순위에 배정할 팀이 부족합니다")
		}
	}
	return quote, nil
}

func (s *PartyDonationScope) makePreview(quote donationQuote, choices []donationChoice) (donationPreview, []map[string]int64, error) {
	preview := donationPreview{Total: quote.Total, Fee: quote.Fee, Rows: make([]donationPreviewRow, 0, len(choices))}
	if len(choices) != len(quote.Slots) {
		return preview, nil, fmt.Errorf("모든 순위의 수령자를 지정해 주세요")
	}
	choices = slices.Clone(choices)
	sort.Slice(choices, func(i, j int) bool { return choices[i].Rank < choices[j].Rank })
	// Bind each recipient to the slot being previewed, not to the order of the caller's slice.
	allocations := make([]map[string]int64, 0, len(choices))
	seen := make(map[int64]bool, len(choices))
	for i, choice := range choices {
		slot := quote.Slots[i]
		if choice.Rank != slot.Rank || choice.No <= 0 || seen[choice.No] {
			return preview, nil, fmt.Errorf("같은 수령자를 두 번 지정할 수 없습니다")
		}
		seen[choice.No] = true
		row := donationPreviewRow{Rank: slot.Rank, Amount: slot.Amount}
		if quote.Mode == "SOLO_PLAY" {
			found := false
			for _, person := range quote.Participants {
				if person.No == choice.No {
					row.Name = person.Name
					found = true
					break
				}
			}
			if !found {
				return preview, nil, fmt.Errorf("지정한 후원 참여자가 바뀌었습니다")
			}
			allocations = append(allocations, map[string]int64{"partyDonationParticipantNo": choice.No, "rank": int64(slot.Rank)})
		} else {
			found := false
			for _, team := range quote.Teams {
				if team.No == choice.No {
					row.Name = team.Name
					found = true
					break
				}
			}
			if !found {
				return preview, nil, fmt.Errorf("지정한 팀이 바뀌었습니다")
			}
			var response struct {
				Participants []donationRecipient `json:"participantList"`
			}
			if err := s.call(http.MethodPost, s.channelPath()+"/party-donation/distribution/team/calc", map[string]int64{
				"partyNo": s.partyNo, "partyDonationSettingNo": quote.SettingNo,
				"partyDonationTeamNo": choice.No, "partyDonationDistributionNo": slot.No,
			}, &response); err != nil {
				return preview, nil, err
			}
			if len(response.Participants) == 0 {
				return preview, nil, fmt.Errorf("팀원별 분배 금액을 확인하지 못했습니다")
			}
			seenPeople := make(map[int64]bool, len(response.Participants))
			for _, person := range response.Participants {
				if person.No <= 0 || seenPeople[person.No] || person.Amount == nil || *person.Amount < 0 {
					return preview, nil, fmt.Errorf("팀원별 분배 금액을 확인하지 못했습니다")
				}
				seenPeople[person.No] = true
			}
			sort.Slice(response.Participants, func(i, j int) bool { return response.Participants[i].No < response.Participants[j].No })
			row.Participants = response.Participants
			allocations = append(allocations, map[string]int64{"partyDonationTeamNo": choice.No,
				"partyDonationDistributionNo": slot.No, "rank": int64(slot.Rank)})
		}
		preview.Rows = append(preview.Rows, row)
	}
	data, err := json.Marshal(struct {
		Channel      string
		Party        int64
		Setting      int64
		Mode         string
		Distribution string
		Slots        []donationSlot
		Choices      []donationChoice
		Preview      donationPreview
	}{s.channel, s.partyNo, quote.SettingNo, quote.Mode, quote.Distribution, quote.Slots, choices, preview})
	if err != nil {
		return preview, nil, err
	}
	digest := sha256.Sum256(data)
	preview.Digest = hex.EncodeToString(digest[:])
	return preview, allocations, nil
}

func (s *PartyDonationScope) finalResult(settingNo int64) (donationResult, error) {
	var result donationResult
	path := fmt.Sprintf("%s/result?partyDonationSettingNo=%d", s.distributionPath(), settingNo)
	if err := s.call(http.MethodGet, path, nil, &result); err != nil {
		return result, err
	}
	if result.Total == nil || result.Fee == nil || *result.Total < 0 || *result.Fee < 0 || *result.Fee > *result.Total ||
		(len(result.Solo.Participants) == 0 && len(result.Team.Teams) == 0) {
		return result, fmt.Errorf("치지직의 분배 결과를 확인하지 못했습니다")
	}
	return result, nil
}

func (scope *PartyDonationScope) Quote(settingNo int64) (donationQuote, *PartyDonationError) {
	quote, err := scope.distributionQuote(settingNo)
	if err != nil {
		return donationQuote{}, &PartyDonationError{PartyDonationConflict, err.Error()}
	}
	return quote, nil
}

func (scope *PartyDonationScope) Preview(req PartyDonationDistributionRequest) (donationPreview, *PartyDonationError) {
	quote, err := scope.distributionQuote(req.SettingNo)
	if err != nil {
		return donationPreview{}, &PartyDonationError{PartyDonationConflict, err.Error()}
	}
	preview, _, err := scope.makePreview(quote, req.Choices)
	if err != nil {
		return donationPreview{}, &PartyDonationError{PartyDonationConflict, err.Error()}
	}
	return preview, nil
}

func (scope *PartyDonationScope) Result(settingNo int64) (donationResult, *PartyDonationError) {
	if _, err := scope.activeHost(); err != nil {
		return donationResult{}, &PartyDonationError{PartyDonationConflict, err.Error()}
	}
	status, err := scope.status(false)
	if err != nil || status.State != partyDonationConfirmed || status.SettingNo != settingNo {
		return donationResult{}, &PartyDonationError{PartyDonationConflict, "같은 파티의 분배 확정 상태를 확인하지 못했습니다."}
	}
	result, err := scope.finalResult(settingNo)
	if err != nil {
		return donationResult{}, &PartyDonationError{PartyDonationUpstream, err.Error()}
	}
	return result, nil
}

func (scope *PartyDonationScope) Confirm(req PartyDonationDistributionRequest) (map[string]any, *PartyDonationError) {
	release, ok := BeginPartyMutation(scope.channel)
	if !ok {
		return map[string]any{}, &PartyDonationError{PartyDonationConflict, "다른 파티 요청을 처리 중입니다."}
	}
	defer release()
	quote, err := scope.distributionQuote(req.SettingNo)
	if err != nil {
		return map[string]any{}, &PartyDonationError{PartyDonationConflict, err.Error()}
	}
	if quote.Locked {
		return map[string]any{}, &PartyDonationError{PartyDonationConflict, "이 후원 건은 이미 분배 확정을 요청했습니다. 치지직 결과를 확인해 주세요."}
	}
	preview, allocations, err := scope.makePreview(quote, req.Choices)
	if err != nil || !strings.EqualFold(preview.Digest, req.Digest) {
		return map[string]any{}, &PartyDonationError{PartyDonationConflict, "수령자 또는 금액이 바뀌었습니다. 미리보기를 다시 확인해 주세요."}
	}
	if _, err := scope.activeHost(); err != nil {
		return map[string]any{}, &PartyDonationError{PartyDonationConflict, "같은 파티의 호스트인지 다시 확인할 수 없습니다."}
	}
	now, err := scope.status(false)
	if err != nil || now.State != partyDonationReview || now.SettingNo != quote.SettingNo || now.Mode != quote.Mode ||
		now.Distribution != quote.Distribution || now.ConfirmLocked {
		return map[string]any{}, &PartyDonationError{PartyDonationConflict, "파티 후원 분배 상태가 바뀌었습니다."}
	}
	route := scope.channelPath() + "/party-donation/distribution/"
	payload := map[string]any{"partyNo": scope.partyNo, "partyDonationSettingNo": req.SettingNo}
	if quote.Mode == "SOLO_PLAY" {
		route += "solo-play/confirm"
		payload["allocations"] = allocations
	} else {
		route += "team-play/confirm"
		payload["confirmTeamRequestList"] = allocations
	}
	if err := reservePartyDonationDispatch("confirm", scope.channel, scope.partyNo, req.SettingNo); err != nil {
		return map[string]any{}, &PartyDonationError{PartyDonationConflict, "이미 요청했거나 요청 기록을 저장할 수 없어 분배를 확정할 수 없습니다."}
	}
	if err := scope.call(http.MethodPost, route, payload, nil); err != nil {
		logWarn("[Party] 파티 후원 분배 확정 응답 불명확 (channel=%s, partyNo=%d, settingNo=%d)", scope.channel, scope.partyNo, req.SettingNo)
		return map[string]any{}, &PartyDonationError{PartyDonationUpstream, "분배 확정 결과를 확인하지 못했습니다. 상태를 먼저 확인해 주세요."}
	}
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-scope.ctx.Done():
		return map[string]any{}, &PartyDonationError{PartyDonationUpstream, "분배 확정 요청 이후 상태 확인 시간이 지났습니다."}
	case <-timer.C:
	}
	after, err := scope.status(false)
	if err != nil || after.State != partyDonationConfirmed || after.SettingNo != req.SettingNo {
		logWarn("[Party] 파티 후원 분배 확정 후 상태 확인 실패 (channel=%s, partyNo=%d, settingNo=%d)", scope.channel, scope.partyNo, req.SettingNo)
		return map[string]any{}, &PartyDonationError{PartyDonationUpstream, "확정 요청을 보냈지만 치지직의 확정 상태를 확인하지 못했습니다."}
	}
	result, err := scope.finalResult(req.SettingNo)
	if err != nil || !scope.current() {
		return map[string]any{}, &PartyDonationError{PartyDonationUpstream, "확정 결과가 아직 준비되지 않았습니다. 결과를 먼저 다시 확인해 주세요."}
	}
	logInfo("[Party] 파티 후원 분배 확정 완료 (channel=%s, partyNo=%d, settingNo=%d)", scope.channel, scope.partyNo, req.SettingNo)
	return map[string]any{"status": after, "result": result}, nil
}
