package app

import (
	"bytes"
	"chzzk-dock/internal/core"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

func (s *Server) rememberSubscriptionCapability(cid string, revision uint64, available *bool, grade string) bool {
	s.activeChannelIDLock.Lock()
	defer s.activeChannelIDLock.Unlock()
	if s.cachedActiveChannelID != cid || s.cachedAccountRevision != revision {
		return false
	}
	if available != nil {
		v := *available
		s.subscriptionAvailable = &v
	}
	switch grade {
	case "ROOKIE", "PRO", "CHALLENGER", "PARTNER":
		s.subscriptionGrade = grade
	}
	return true
}

func (s *Server) subscriptionUnsupported(cid string) bool {
	s.activeChannelIDLock.RLock()
	defer s.activeChannelIDLock.RUnlock()
	if cid != s.cachedActiveChannelID {
		return false
	}
	if s.subscriptionGrade != "" {
		return s.subscriptionGrade == "ROOKIE"
	}
	return s.subscriptionAvailable != nil && !*s.subscriptionAvailable
}

func (s *Server) fetchDonationsFromChzzk(channelId string) (*CleanDonations, error) {
	pathDon := fmt.Sprintf("/manage/v1/channels/%s/donations/setting", channelId)
	statusDon, dataDon, errDon := s.callChzzk("GET", pathDon, nil, true)
	if errDon != nil || statusDon != http.StatusOK {
		if errDon != nil {
			core.LogWarn("[BFF] 후원 설정 조회 실패 (status: %d): %v", statusDon, errDon)
		}
		return nil, fmt.Errorf("후원 설정 조회 실패 (status: %d)", statusDon)
	}

	var rawDon struct {
		Content struct {
			ChatDonationActive    bool `json:"chatDonationActive"`
			VideoDonationActive   bool `json:"videoDonationActive"`
			MissionDonationActive bool `json:"missionDonationActive"`
		} `json:"content"`
	}
	if err := json.Unmarshal(dataDon, &rawDon); err != nil {
		return nil, fmt.Errorf("후원 설정 응답 오류: %w", err)
	}

	unsupported := s.subscriptionUnsupported(channelId)
	subUnavailable := !unsupported
	subActive := false
	pathSub := fmt.Sprintf("/manage/v1/channels/%s/donations/subscription-alert-setting", channelId)
	if !unsupported {
		statusSub, dataSub, errSub := s.callChzzk("GET", pathSub, nil, true)
		if errSub == nil && statusSub == http.StatusOK {
			var rawSub struct {
				Content struct {
					AlertActive *bool `json:"alertActive"`
				} `json:"content"`
			}
			if err := json.Unmarshal(dataSub, &rawSub); err == nil && rawSub.Content.AlertActive != nil {
				subActive = *rawSub.Content.AlertActive
				subUnavailable = false
			}
		}

	}
	return &CleanDonations{
		Chat:                    rawDon.Content.ChatDonationActive,
		Video:                   rawDon.Content.VideoDonationActive,
		Mission:                 rawDon.Content.MissionDonationActive,
		Subscription:            subActive,
		SubscriptionUnavailable: subUnavailable,
		SubscriptionUnsupported: unsupported,
	}, nil
}

func (s *Server) updateDonationActiveOnChzzk(channelId string, dType string, active bool) error {
	path := fmt.Sprintf("/manage/v1/channels/%s/donations/active-setting", channelId)
	body, _ := json.Marshal(map[string]any{
		"donationType": dType,
		"active":       active,
	})
	status, _, err := s.callChzzk("PUT", path, body, true)
	if err != nil || status != http.StatusOK {
		return fmt.Errorf("후원 설정 토글 실패 (status: %d)", status)
	}
	return nil
}

func (s *Server) updateSubscriptionAlertOnChzzk(channelId string, active bool) error {
	path := fmt.Sprintf("/manage/v1/channels/%s/donations/subscription-alert-setting", channelId)
	patchStatus, _, patchErr := s.mergeChzzkSettingMap(context.Background(), http.MethodPatch, path, map[string]any{"alertActive": active})
	if patchErr != nil || patchStatus != http.StatusOK {
		return fmt.Errorf("구독 알림 설정 변경 실패 (status: %d)", patchStatus)
	}
	return nil
}

// 채팅 모드 핸들러

func (s *Server) handleChzzkDonationsGet(w http.ResponseWriter, r *http.Request) {
	handleChzzkGet(w, r, s.requireChannelID, s.fetchDonationsFromChzzk)
}

func (s *Server) requireDonationChannel(w http.ResponseWriter, r *http.Request) (string, bool) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return "", false
	}
	if expected := r.Header.Get("X-ChzzkDock-Channel"); expected != "" && expected != cid {
		respondChannelSessionChanged(w)
		return "", false
	}
	return cid, true
}

func (s *Server) handleChzzkDonationToggle(target string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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

		var updateErr error
		switch strings.ToLower(target) {
		case "chat":
			updateErr = s.updateDonationActiveOnChzzk(cid, "CHAT", req.Enabled)
		case "video":
			updateErr = s.updateDonationActiveOnChzzk(cid, "VIDEO", req.Enabled)
		case "mission":
			updateErr = s.updateDonationActiveOnChzzk(cid, "MISSION", req.Enabled)
		case "subscription":
			if s.subscriptionUnsupported(cid) {
				respondErr(w, http.StatusForbidden, "구독 알림을 사용할 수 없는 채널입니다.")
				return
			}
			updateErr = s.updateSubscriptionAlertOnChzzk(cid, req.Enabled)
		default:
			respondErr(w, http.StatusBadRequest, "알 수 없는 후원 유형입니다.")
			return
		}

		if updateErr != nil {
			respondErr(w, http.StatusBadGateway, updateErr.Error())
			return
		}

		don, err := s.fetchDonationsFromChzzk(cid)
		if err != nil {
			core.LogWarn("[BFF] 최신 후원 설정 동기화 실패: %v", err)
			respondOK(w, map[string]any{"refreshFailed": true, target: req.Enabled})
			return
		}
		respondOK(w, don)
	}
}

// 후원 세부 설정과 정산 수익

type CleanDonationDetails struct {
	Chat         any `json:"chat"`
	Video        any `json:"video"`
	Mission      any `json:"mission"`
	Subscription any `json:"subscription,omitempty"`
}

func (s *Server) fetchDonationDetailsFromChzzk(channelId string) *CleanDonationDetails {
	details := &CleanDonationDetails{}
	targets := []struct {
		path string
		dest *any
	}{
		{fmt.Sprintf("/manage/v1/channels/%s/donations/chat-setting", channelId), &details.Chat},
		{fmt.Sprintf("/manage/v1/channels/%s/donations/video-setting", channelId), &details.Video},
		{fmt.Sprintf("/manage/v1/channels/%s/donations/mission/setting", channelId), &details.Mission},
	}

	if !s.subscriptionUnsupported(channelId) {
		targets = append(targets, struct {
			path string
			dest *any
		}{fmt.Sprintf("/manage/v1/channels/%s/donations/subscription-alert-setting", channelId), &details.Subscription})
	}
	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		go func(path string, dest *any) {
			defer wg.Done()
			status, data, err := s.callChzzk("GET", path, nil, true)
			if err == nil && status == http.StatusOK {
				var raw struct {
					Content any `json:"content"`
				}
				if json.Unmarshal(data, &raw) == nil && raw.Content != nil {
					*dest = raw.Content
				}
			}
		}(t.path, t.dest)
	}
	wg.Wait()
	return details
}

func (s *Server) handleChzzkDonationDetailsGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireDonationChannel(w, r)
	if !ok {
		return
	}
	respondOK(w, s.fetchDonationDetailsFromChzzk(cid))
}

func respondRawJSON(w http.ResponseWriter, data []byte) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		respondOK(w, map[string]any{})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendBytes(w, trimmed, "application/json; charset=utf-8")
}

func (s *Server) readDonationDetailUpdate(w http.ResponseWriter, r *http.Request) (string, map[string]any, bool) {
	cid, ok := s.requireDonationChannel(w, r)
	var body map[string]any
	if !ok || !bindJSON(w, r, &body) {
		return "", nil, false
	}
	if body == nil {
		respondErr(w, http.StatusBadRequest, "요청 본문이 올바르지 않습니다.")
		return "", nil, false
	}
	return cid, body, true
}

func (s *Server) handleChzzkDonationDetailChatPut(w http.ResponseWriter, r *http.Request) {
	cid, body, ok := s.readDonationDetailUpdate(w, r)
	if !ok {
		return
	}

	if exp, ok := body["exposureDonationAmount"]; ok {
		expPath := fmt.Sprintf("/manage/v1/channels/%s/donations/chat-setting/exposure_amount", cid)
		expBody, _ := json.Marshal(map[string]any{"exposureDonationAmount": exp})
		status, _, err := s.callChzzk("PUT", expPath, expBody, true)
		if err != nil || status != http.StatusOK {
			respondErr(w, http.StatusBadGateway, "노출 금액 설정 실패")
			return
		}
		if len(body) == 1 {
			respondOK(w, map[string]string{"status": "ok"})
			return
		}
	}

	// 부분 수정으로 전달되지 않은 기존 필드는 유지한다.
	chatPath := fmt.Sprintf("/manage/v1/channels/%s/donations/chat-setting", cid)
	status, data, err := s.mergeChzzkSettingMap(r.Context(), http.MethodPut, chatPath, body)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "채팅 후원 조건 저장 실패")
		return
	}

	if activeVal, ok := body["donationActive"].(bool); ok {
		_ = s.updateDonationActiveOnChzzk(cid, "CHAT", activeVal)
	}

	respondRawJSON(w, data)
}

func (s *Server) handleChzzkDonationDetailVideoPut(w http.ResponseWriter, r *http.Request) {
	cid, body, ok := s.readDonationDetailUpdate(w, r)
	if !ok {
		return
	}

	videoPath := fmt.Sprintf("/manage/v1/channels/%s/donations/video-setting", cid)
	status, data, err := s.mergeChzzkSettingMap(r.Context(), http.MethodPut, videoPath, body)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "영상 후원 설정 저장 실패")
		return
	}

	if activeVal, ok := body["donationActive"].(bool); ok {
		_ = s.updateDonationActiveOnChzzk(cid, "VIDEO", activeVal)
	}

	respondRawJSON(w, data)
}

func (s *Server) handleChzzkDonationDetailMissionPut(w http.ResponseWriter, r *http.Request) {
	cid, body, ok := s.readDonationDetailUpdate(w, r)
	if !ok {
		return
	}
	body["channelId"] = cid

	missionPath := fmt.Sprintf("/manage/v1/channels/%s/donations/mission/setting", cid)
	status, data, err := s.mergeChzzkSettingMap(r.Context(), http.MethodPut, missionPath, body)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "미션 후원 설정 저장 실패")
		return
	}

	if activeVal, ok := body["donationActive"].(bool); ok {
		_ = s.updateDonationActiveOnChzzk(cid, "MISSION", activeVal)
	}

	respondRawJSON(w, data)
}

func (s *Server) handleChzzkDonationDetailSubscriptionPatch(w http.ResponseWriter, r *http.Request) {
	cid, body, ok := s.readDonationDetailUpdate(w, r)
	if !ok {
		return
	}

	if s.subscriptionUnsupported(cid) {
		respondErr(w, http.StatusForbidden, "구독 알림을 사용할 수 없는 채널입니다.")
		return
	}
	subPath := fmt.Sprintf("/manage/v1/channels/%s/donations/subscription-alert-setting", cid)
	status, data, err := s.mergeChzzkSettingMap(r.Context(), http.MethodPatch, subPath, body)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "구독 알림 설정 저장 실패")
		return
	}

	respondRawJSON(w, data)
}

func validRevenueSummaryMonth(data []byte, yearMonth string) bool {
	var summary struct {
		List []json.RawMessage `json:"summaryList"`
	}
	if json.Unmarshal(data, &summary) != nil || summary.List == nil || len(summary.List) > 1 {
		return false
	}
	if len(summary.List) == 0 {
		return true
	}
	var item *struct {
		YearMonth json.RawMessage `json:"yearMonth"`
	}
	if json.Unmarshal(summary.List[0], &item) != nil || item == nil {
		return false
	}
	raw := bytes.TrimSpace(item.YearMonth)
	// Some upstream rows omit the month; the request itself is scoped to one month.
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return true
	}
	var stamp string
	if raw[0] == '"' {
		return json.Unmarshal(raw, &stamp) == nil && (stamp == yearMonth || stamp == yearMonth[:4]+"-"+yearMonth[4:])
	}
	if raw[0] != '[' {
		return string(raw) == yearMonth
	}
	var pair []json.RawMessage
	if json.Unmarshal(raw, &pair) != nil || len(pair) != 2 {
		return false
	}
	// The upstream array representation can use either numeric or quoted components.
	part := func(raw json.RawMessage) string {
		if len(raw) != 0 && raw[0] == '"' {
			var value string
			if json.Unmarshal(raw, &value) == nil {
				return value
			}
		}
		return string(raw)
	}
	year, month := part(pair[0]), part(pair[1])
	if len(month) == 1 {
		month = "0" + month
	}
	return year == yearMonth[:4] && month == yearMonth[4:]
}

func (s *Server) handleChzzkRevenueSummaryGet(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.activeChannelSession(w, r)
	if request == nil {
		return
	}
	ym := r.URL.Query().Get("yearMonth")
	if ym == "" {
		ym = r.URL.Query().Get("fromYearMonth")
	}
	if ym == "" {
		ym = time.Now().Format("200601")
	}
	if !revenueYearMonthRegex.MatchString(ym) || ym[4:] < "01" || ym[4:] > "12" {
		respondErr(w, http.StatusBadRequest, "잘못된 연월 형식입니다 (YYYYMM).")
		return
	}

	path := fmt.Sprintf("/manage/v2/channels/%s/revenue/summary?channelId=%s&fromYearMonth=%s&toYearMonth=%s", cid, cid, ym, ym)
	status, data, err := request(r.Context(), http.MethodGet, path, nil, "")
	if !current() {
		return
	}
	if err != nil {
		respondErr(w, http.StatusBadGateway, "정산 수익 조회에 실패했습니다.")
		return
	}
	if status == http.StatusForbidden {
		respondErr(w, http.StatusForbidden, "수익 창출 계약(프로/파트너) 이후 확인 가능합니다.")
		return
	}
	if status != http.StatusOK {
		respondErr(w, status, fmt.Sprintf("정산 수익 조회 오류 (status: %d)", status))
		return
	}
	var raw struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(data, &raw) == nil && len(raw.Content) > 0 {
		data = raw.Content
	}
	if !validRevenueSummaryMonth(data, ym) {
		respondErr(w, http.StatusBadGateway, "월간 수익 내역을 확인할 수 없습니다.")
		return
	}
	w.Header().Set("X-ChzzkDock-YearMonth", ym)
	respondRawJSON(w, data)
}

// 스트림 키와 방송 위젯

// CleanStreamingUrls: 방송 8대 위젯 오버레이 URL
var donationTestEndpointByType = map[string]string{
	"chat":       "donation-test",
	"video":      "video-donation-test",
	"mission":    "mission-donation-test",
	"party":      "party-donation-test",
	"fever-time": "fevertime-test",
}

func (s *Server) handleChzzkDonationTestPost(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.captureDisplayedChannel(w, r)
	if request == nil {
		return
	}
	var req struct {
		Type string `json:"type"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	endpoint, ok := donationTestEndpointByType[strings.TrimSpace(req.Type)]
	if !ok {
		respondErr(w, http.StatusBadRequest, "지원하지 않는 테스트 알림 유형입니다.")
		return
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/chats/%s", cid, endpoint)
	if !requireCurrentChannelSession(w, current) {
		return
	}
	status, reply, err := request(r.Context(), http.MethodPost, path, nil, "")
	if !requireCurrentChannelSession(w, current) {
		return
	}
	if err != nil || status < 200 || status >= 300 || (req.Type == "fever-time" && !core.ManagementActionOK(status, reply)) {
		respondErr(w, http.StatusBadGateway, fmt.Sprintf("테스트 알림 발송 실패 (status: %d)", status))
		return
	}
	respondOK(w, map[string]string{"type": req.Type})
}

// 채널 프로필
