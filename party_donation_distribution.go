package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"chzzk-dock/core"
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

type donationDistributionRequest struct {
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

func (s *partyDonationScope) distributionPath() string {
	return fmt.Sprintf("%s/parties/%d/party-donation/distribution", s.channelPath(), s.partyNo)
}

func (s *partyDonationScope) distributionQuote(settingNo int64) (donationQuote, error) {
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

func (s *partyDonationScope) makePreview(quote donationQuote, choices []donationChoice) (donationPreview, error) {
	preview := donationPreview{Total: quote.Total, Fee: quote.Fee, Rows: make([]donationPreviewRow, 0, len(choices))}
	if len(choices) != len(quote.Slots) {
		return preview, fmt.Errorf("모든 순위의 수령자를 지정해 주세요")
	}
	sort.Slice(choices, func(i, j int) bool { return choices[i].Rank < choices[j].Rank })
	seen := make(map[int64]bool, len(choices))
	for i, choice := range choices {
		slot := quote.Slots[i]
		if choice.Rank != slot.Rank || choice.No <= 0 || seen[choice.No] {
			return preview, fmt.Errorf("같은 수령자를 두 번 지정할 수 없습니다")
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
				return preview, fmt.Errorf("지정한 후원 참여자가 바뀌었습니다")
			}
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
				return preview, fmt.Errorf("지정한 팀이 바뀌었습니다")
			}
			var response struct {
				Participants []donationRecipient `json:"participantList"`
			}
			if err := s.call(http.MethodPost, s.channelPath()+"/party-donation/distribution/team/calc", map[string]int64{
				"partyNo": s.partyNo, "partyDonationSettingNo": quote.SettingNo,
				"partyDonationTeamNo": choice.No, "partyDonationDistributionNo": slot.No,
			}, &response); err != nil {
				return preview, err
			}
			if len(response.Participants) == 0 {
				return preview, fmt.Errorf("팀원별 분배 금액을 확인하지 못했습니다")
			}
			seenPeople := make(map[int64]bool, len(response.Participants))
			for _, person := range response.Participants {
				if person.No <= 0 || seenPeople[person.No] || person.Amount == nil || *person.Amount < 0 {
					return preview, fmt.Errorf("팀원별 분배 금액을 확인하지 못했습니다")
				}
				seenPeople[person.No] = true
			}
			sort.Slice(response.Participants, func(i, j int) bool { return response.Participants[i].No < response.Participants[j].No })
			row.Participants = response.Participants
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
		return preview, err
	}
	digest := sha256.Sum256(data)
	preview.Digest = hex.EncodeToString(digest[:])
	return preview, nil
}

func handleNativePartyDonationQuote(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	partyNo, _ := strconv.ParseInt(q.Get("partyNo"), 10, 64)
	settingNo, _ := strconv.ParseInt(q.Get("partyDonationSettingNo"), 10, 64)
	scope, ok := openPartyDonationScope(w, r, q.Get("channelId"), partyNo)
	if !ok {
		return
	}
	defer scope.cancel()
	quote, err := scope.distributionQuote(settingNo)
	if err != nil {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	respondOK(w, quote)
}

func handleNativePartyDonationPreview(w http.ResponseWriter, r *http.Request) {
	var req donationDistributionRequest
	if !bindJSON(w, r, &req) {
		return
	}
	scope, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer scope.cancel()
	quote, err := scope.distributionQuote(req.SettingNo)
	if err != nil {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	preview, err := scope.makePreview(quote, req.Choices)
	if err != nil {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	respondOK(w, preview)
}

func (s *partyDonationScope) finalResult(settingNo int64) (donationResult, error) {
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

func handleNativePartyDonationResult(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	partyNo, _ := strconv.ParseInt(q.Get("partyNo"), 10, 64)
	settingNo, _ := strconv.ParseInt(q.Get("partyDonationSettingNo"), 10, 64)
	scope, ok := openPartyDonationScope(w, r, q.Get("channelId"), partyNo)
	if !ok {
		return
	}
	defer scope.cancel()
	if _, err := scope.activeHost(); err != nil {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	status, err := scope.status(false)
	if err != nil || status.State != partyDonationConfirmed || status.SettingNo != settingNo {
		respondErr(w, http.StatusConflict, "같은 파티의 분배 확정 상태를 확인하지 못했습니다.")
		return
	}
	result, err := scope.finalResult(settingNo)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, result)
}

func handleNativePartyDonationConfirm(w http.ResponseWriter, r *http.Request) {
	var req donationDistributionRequest
	if !bindJSON(w, r, &req) {
		return
	}
	if len(req.Digest) != 64 {
		respondErr(w, http.StatusBadRequest, "최종 분배 금액을 먼저 확인해 주세요.")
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
	quote, err := scope.distributionQuote(req.SettingNo)
	if err != nil {
		respondErr(w, http.StatusConflict, err.Error())
		return
	}
	if quote.Locked {
		respondErr(w, http.StatusConflict, "이 후원 건은 이미 분배 확정을 요청했습니다. 치지직 결과를 확인해 주세요.")
		return
	}
	preview, err := scope.makePreview(quote, req.Choices)
	if err != nil || !strings.EqualFold(preview.Digest, req.Digest) {
		respondErr(w, http.StatusConflict, "수령자 또는 금액이 바뀌었습니다. 미리보기를 다시 확인해 주세요.")
		return
	}
	if _, err := scope.activeHost(); err != nil {
		respondErr(w, http.StatusConflict, "같은 파티의 호스트인지 다시 확인할 수 없습니다.")
		return
	}
	now, err := scope.status(false)
	if err != nil || now.State != partyDonationReview || now.SettingNo != quote.SettingNo || now.Mode != quote.Mode ||
		now.Distribution != quote.Distribution || now.ConfirmLocked {
		respondErr(w, http.StatusConflict, "파티 후원 분배 상태가 바뀌었습니다.")
		return
	}
	route := scope.channelPath() + "/party-donation/distribution/"
	payload := map[string]any{"partyNo": scope.partyNo, "partyDonationSettingNo": req.SettingNo}
	items := make([]map[string]int64, 0, len(req.Choices))
	for i, choice := range req.Choices {
		if quote.Mode == "SOLO_PLAY" {
			items = append(items, map[string]int64{"partyDonationParticipantNo": choice.No, "rank": int64(choice.Rank)})
		} else {
			items = append(items, map[string]int64{"partyDonationTeamNo": choice.No,
				"partyDonationDistributionNo": quote.Slots[i].No, "rank": int64(choice.Rank)})
		}
	}
	if quote.Mode == "SOLO_PLAY" {
		route += "solo-play/confirm"
		payload["allocations"] = items
	} else {
		route += "team-play/confirm"
		payload["confirmTeamRequestList"] = items
	}
	if err := core.ReservePartyDonationDispatch("confirm", scope.channel, scope.partyNo, req.SettingNo); err != nil {
		respondErr(w, http.StatusConflict, "이미 요청했거나 요청 기록을 저장할 수 없어 분배를 확정할 수 없습니다.")
		return
	}
	if err := scope.call(http.MethodPost, route, payload, nil); err != nil {
		respondErr(w, http.StatusBadGateway, "분배 확정 결과를 확인하지 못했습니다. 상태를 먼저 확인해 주세요.")
		return
	}
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-scope.ctx.Done():
		respondErr(w, http.StatusBadGateway, "분배 확정 요청 이후 상태 확인 시간이 지났습니다.")
		return
	case <-timer.C:
	}
	after, err := scope.status(false)
	if err != nil || after.State != partyDonationConfirmed || after.SettingNo != req.SettingNo {
		respondErr(w, http.StatusBadGateway, "확정 요청을 보냈지만 치지직의 확정 상태를 확인하지 못했습니다.")
		return
	}
	result, err := scope.finalResult(req.SettingNo)
	if err != nil || !scope.current() {
		respondErr(w, http.StatusBadGateway, "확정 결과가 아직 준비되지 않았습니다. 결과를 먼저 다시 확인해 주세요.")
		return
	}
	respondOK(w, map[string]any{"status": after, "result": result})
}
