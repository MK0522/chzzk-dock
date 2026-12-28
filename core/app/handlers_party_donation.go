package app

import (
	"chzzk-dock/core"
	"context"
	"net/http"
	"strconv"
	"time"
)

func openPartyDonationScope(w http.ResponseWriter, r *http.Request, channel string, partyNo int64) (*core.PartyDonationScope, context.CancelFunc, bool) {
	if partyNo <= 0 || !channelIdRegex.MatchString(channel) {
		respondErr(w, http.StatusBadRequest, "파티 정보를 확인할 수 없습니다.")
		return nil, nil, false
	}
	cid, ok := requireChannelID(w, r)
	if !ok {
		return nil, nil, false
	}
	if cid != channel {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return nil, nil, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
	request, current := partySession(cid)
	return core.NewPartyDonationScope(ctx, cid, partyNo, current, channelIdRegex.MatchString, request), cancel, true
}

func writePartyDonationResponse(w http.ResponseWriter, result any, failure *core.PartyDonationError) {
	if failure == nil {
		respondOK(w, result)
		return
	}
	status := http.StatusConflict
	switch failure.Kind {
	case core.PartyDonationInvalid:
		status = http.StatusBadRequest
	case core.PartyDonationUpstream:
		status = http.StatusBadGateway
	}
	respondErr(w, status, failure.Message)
}

func handleNativePartyDonationStatus(w http.ResponseWriter, r *http.Request) {
	partyNo, _ := strconv.ParseInt(r.URL.Query().Get("partyNo"), 10, 64)
	scope, cancel, ok := openPartyDonationScope(w, r, r.URL.Query().Get("channelId"), partyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Status()
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Channel  string                  `json:"channelId"`
		PartyNo  int64                   `json:"partyNo"`
		Settings core.PartyDonationStart `json:"settings"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	scope, cancel, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Start(req.Settings)
	writePartyDonationResponse(w, result, failure)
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
	scope, cancel, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Finish(req.SettingNo)
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationSettingQuery[T any](w http.ResponseWriter, r *http.Request, run func(*core.PartyDonationScope, int64) (T, *core.PartyDonationError)) {
	q := r.URL.Query()
	partyNo, _ := strconv.ParseInt(q.Get("partyNo"), 10, 64)
	settingNo, _ := strconv.ParseInt(q.Get("partyDonationSettingNo"), 10, 64)
	scope, cancel, ok := openPartyDonationScope(w, r, q.Get("channelId"), partyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := run(scope, settingNo)
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationQuote(w http.ResponseWriter, r *http.Request) {
	handleNativePartyDonationSettingQuery(w, r, (*core.PartyDonationScope).Quote)
}

func handleNativePartyDonationPreview(w http.ResponseWriter, r *http.Request) {
	var req core.PartyDonationDistributionRequest
	if !bindJSON(w, r, &req) {
		return
	}
	scope, cancel, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Preview(req)
	writePartyDonationResponse(w, result, failure)
}

func handleNativePartyDonationResult(w http.ResponseWriter, r *http.Request) {
	handleNativePartyDonationSettingQuery(w, r, (*core.PartyDonationScope).Result)
}

func handleNativePartyDonationConfirm(w http.ResponseWriter, r *http.Request) {
	var req core.PartyDonationDistributionRequest
	if !bindJSON(w, r, &req) {
		return
	}
	if len(req.Digest) != 64 {
		respondErr(w, http.StatusBadRequest, "최종 분배 금액을 먼저 확인해 주세요.")
		return
	}
	scope, cancel, ok := openPartyDonationScope(w, r, req.Channel, req.PartyNo)
	if !ok {
		return
	}
	defer cancel()
	result, failure := scope.Confirm(req)
	writePartyDonationResponse(w, result, failure)
}
