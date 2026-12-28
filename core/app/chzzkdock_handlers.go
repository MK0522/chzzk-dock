package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"chzzk-dock/core"
)

// 치지직의 여러 응답을 독 화면에 필요한 값만 담은 JSON으로 합친다.
type CleanChatMode struct {
	EmojiOnly bool `json:"emojiOnly"`
	SlowSec   int  `json:"slowSec"`
}

type CleanDonations struct {
	Chat         bool `json:"chat"`
	Video        bool `json:"video"`
	Mission      bool `json:"mission"`
	Subscription bool `json:"subscription"`
}

type CleanChannelProfile struct {
	ChannelID             string `json:"channelId"`
	Nickname              string `json:"nickname"`
	ProfileImageURL       string `json:"profileImageUrl"`
	FollowerCount         int    `json:"followerCount"`
	IsLive                bool   `json:"isLive"`
	SubscriptionAvailable bool   `json:"subscriptionAvailable"`
}

type CleanLiveStatus struct {
	Status              string `json:"status"`
	IsLive              bool   `json:"isLive"`
	ConcurrentUserCount int    `json:"concurrentUserCount"`
}

type CleanChatRule struct {
	ChatAvailableGroup            string `json:"chatAvailableGroup"`
	MinFollowerMinute             int    `json:"minFollowerMinute"`
	AllowSubscriberInFollowerMode bool   `json:"allowSubscriberInFollowerMode"`
}

// requireChannelID: 현재 활성 세션 쿠키에서 채널 ID를 조회하고, 없으면 401 응답을 전송합니다.
func requireChannelID(w http.ResponseWriter, _ *http.Request) (string, bool) {
	if id := resolveActiveChannelId(); id != "" {
		return id, true
	}
	respondErr(w, http.StatusUnauthorized, "로그인이 필요하거나 채널 식별자를 확인할 수 없습니다.")
	return "", false
}

// mergeChzzkSettingMap: 치지직 실시간 설정을 GET한 뒤 기존 Content 위에 변경 필드만 병합해 PUT/PATCH 전송합니다.
func mergeChzzkSettingMap(ctx context.Context, method, path string, updates map[string]any) (int, []byte, error) {
	getStatus, getData, getErr := callChzzkCtx(ctx, http.MethodGet, path, nil, true)
	if getErr != nil || getStatus != http.StatusOK {
		return getStatus, getData, getErr
	}
	var raw struct {
		Content map[string]any `json:"content"`
	}
	if err := json.Unmarshal(getData, &raw); err != nil || raw.Content == nil {
		return http.StatusBadGateway, nil, fmt.Errorf("기존 설정을 읽을 수 없습니다")
	}
	merged := raw.Content
	for k, v := range updates {
		merged[k] = v
	}
	payload, _ := json.Marshal(merged)
	return callChzzkCtx(ctx, method, path, payload, true)
}

var errChzzkRedirectBlocked = errors.New("CHZZK-REDIRECT-BLOCKED: 치지직 API 주소 변경을 따라가지 않았습니다.")

func checkChzzkRedirect(next *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) >= 10 {
		return errChzzkRedirectBlocked
	}
	first := via[0]
	if first.Method != http.MethodGet && first.Method != http.MethodHead {
		return errChzzkRedirectBlocked
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		return "443"
	}
	if first.URL.Scheme != "https" || next.URL.Scheme != "https" || next.URL.User != nil ||
		!strings.EqualFold(first.URL.Hostname(), next.URL.Hostname()) || port(first.URL) != port(next.URL) {
		return errChzzkRedirectBlocked
	}
	return nil
}

func doChzzkRequestCtx(ctx context.Context, method, targetURL string, bodyReader io.Reader, contentType string, withAuth bool) (int, []byte, error) {
	var auth *core.Config
	if withAuth {
		cfg := core.LoadConfig()
		auth = &cfg
	}
	return doChzzkRequestWithConfig(ctx, httpClient, method, targetURL, bodyReader, contentType, auth)
}

func doChzzkRequestWithConfig(ctx context.Context, client *http.Client, method, targetURL string, bodyReader io.Reader, contentType string, auth *core.Config) (int, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return http.StatusInternalServerError, nil, err
	}
	req.Header.Set("User-Agent", USER_AGENT)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	if auth != nil {
		if auth.NidAut == "" || auth.NidSes == "" {
			return http.StatusUnauthorized, nil, fmt.Errorf("네이버 로그인 쿠키가 설정되지 않았습니다.")
		}
		req.Header.Set("Cookie", fmt.Sprintf("NID_AUT=%s; NID_SES=%s", auth.NidAut, auth.NidSes))
		req.Header.Set("Origin", "https://chzzk.naver.com")
		req.Header.Set("Referer", "https://chzzk.naver.com/")
	}

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errChzzkRedirectBlocked) {
			core.LogWarn("[BFF] %s", errChzzkRedirectBlocked)
			return http.StatusBadGateway, nil, errChzzkRedirectBlocked
		}
		return http.StatusBadGateway, nil, err
	}
	defer resp.Body.Close()

	respBytes, err := core.ReadBodyLimited(resp.Body, 4<<20)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, respBytes, nil
}

// withAuth가 true이면 네이버 로그인 쿠키(NID_AUT, NID_SES)와 보안 헤더를 자동 주입합니다.
func callChzzk(method, path string, bodyBytes []byte, withAuth bool) (int, []byte, error) {
	return callChzzkCtx(context.Background(), method, path, bodyBytes, withAuth)
}

func callChzzkCtx(ctx context.Context, method, path string, bodyBytes []byte, withAuth bool) (int, []byte, error) {
	var bodyReader io.Reader
	contentType := ""
	if len(bodyBytes) > 0 {
		bodyReader = bytes.NewReader(bodyBytes)
		if withAuth {
			contentType = "application/json"
		}
	}
	return doChzzkRequestCtx(ctx, method, chzzkApiBaseURL+path, bodyReader, contentType, withAuth)
}

// 채팅 모드

func fetchChatModeFromChzzk(channelId string) (*CleanChatMode, error) {
	path := core.ManagementPath(channelId, core.ManageChatMode)
	status, data, err := callChzzk("GET", path, nil, true)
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

func updateChatModeOnChzzk(channelID, field string, patch core.ChatModeFields, failure string) error {
	body, _ := json.Marshal(patch)
	status, _, err := callChzzk("PATCH", core.ManagementPath(channelID, core.ManageChatMode+field), body, true)
	if err != nil || status != http.StatusOK {
		return fmt.Errorf("%s (status: %d)", failure, status)
	}
	return nil
}

// 후원

func fetchDonationsFromChzzk(channelId string) (*CleanDonations, error) {
	pathDon := fmt.Sprintf("/manage/v1/channels/%s/donations/setting", channelId)
	statusDon, dataDon, errDon := callChzzk("GET", pathDon, nil, true)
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
	_ = json.Unmarshal(dataDon, &rawDon)

	// 구독 알림 조회 권한이 없는 채널은 기본값 false를 유지한다.
	subActive := false
	pathSub := fmt.Sprintf("/manage/v1/channels/%s/donations/subscription-alert-setting", channelId)
	statusSub, dataSub, errSub := callChzzk("GET", pathSub, nil, true)
	if errSub == nil && statusSub == http.StatusOK {
		var rawSub struct {
			Content struct {
				AlertActive *bool `json:"alertActive"`
			} `json:"content"`
		}
		if err := json.Unmarshal(dataSub, &rawSub); err == nil && rawSub.Content.AlertActive != nil {
			subActive = *rawSub.Content.AlertActive
		}
	}

	return &CleanDonations{
		Chat:         rawDon.Content.ChatDonationActive,
		Video:        rawDon.Content.VideoDonationActive,
		Mission:      rawDon.Content.MissionDonationActive,
		Subscription: subActive,
	}, nil
}

func updateDonationActiveOnChzzk(channelId string, dType string, active bool) error {
	path := fmt.Sprintf("/manage/v1/channels/%s/donations/active-setting", channelId)
	body, _ := json.Marshal(map[string]any{
		"donationType": dType,
		"active":       active,
	})
	status, _, err := callChzzk("PUT", path, body, true)
	if err != nil || status != http.StatusOK {
		return fmt.Errorf("후원 설정 토글 실패 (status: %d)", status)
	}
	return nil
}

func updateSubscriptionAlertOnChzzk(channelId string, active bool) error {
	path := fmt.Sprintf("/manage/v1/channels/%s/donations/subscription-alert-setting", channelId)
	patchStatus, _, patchErr := mergeChzzkSettingMap(context.Background(), http.MethodPatch, path, map[string]any{"alertActive": active})
	if patchErr != nil || patchStatus != http.StatusOK {
		return fmt.Errorf("구독 알림 설정 변경 실패 (status: %d)", patchStatus)
	}
	return nil
}

// 채팅 모드 핸들러

func handleChzzkChatModeGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireDonationChannel(w, r)
	if !ok {
		return
	}
	mode, err := fetchChatModeFromChzzk(cid)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, mode)
}

func handleChzzkChatEmojiPut(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireDonationChannel(w, r)
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if err := updateChatModeOnChzzk(cid, "/emoji", core.ChatModeFields{ChatEmojiMode: &req.Enabled}, "이모티콘 전용 모드 변경 실패"); err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondUpdatedChatMode(w, cid)
}

func handleChzzkChatSlowPut(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireDonationChannel(w, r)
	if !ok {
		return
	}
	var req struct {
		SlowSec int `json:"slowSec"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	if err := updateChatModeOnChzzk(cid, "/slow", core.ChatModeFields{ChatSlowModeSec: &req.SlowSec}, "저속 모드 변경 실패"); err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondUpdatedChatMode(w, cid)
}

func respondUpdatedChatMode(w http.ResponseWriter, cid string) {
	mode, err := fetchChatModeFromChzzk(cid)
	if err != nil {
		respondErr(w, http.StatusBadGateway, "채팅 모드 변경 결과 확인 실패")
		return
	}
	if cid != GetCachedActiveChannelId() {
		respondChannelSessionChanged(w)
		return
	}
	data, _ := json.Marshal(struct {
		ChannelID string `json:"channelId"`
		*CleanChatMode
	}{cid, mode})
	broadcastDockEvent("chat-mode", string(data))
	respondOK(w, mode)
}

// 후원 제어 핸들러

func handleChzzkDonationsGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	don, err := fetchDonationsFromChzzk(cid)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, don)
}

func requireDonationChannel(w http.ResponseWriter, r *http.Request) (string, bool) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return "", false
	}
	if expected := r.Header.Get("X-ChzzkDock-Channel"); expected != "" && expected != cid {
		respondChannelSessionChanged(w)
		return "", false
	}
	return cid, true
}

func handleChzzkDonationToggle(target string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cid, ok := requireDonationChannel(w, r)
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
			updateErr = updateDonationActiveOnChzzk(cid, "CHAT", req.Enabled)
		case "video":
			updateErr = updateDonationActiveOnChzzk(cid, "VIDEO", req.Enabled)
		case "mission":
			updateErr = updateDonationActiveOnChzzk(cid, "MISSION", req.Enabled)
		case "subscription", "sub":
			updateErr = updateSubscriptionAlertOnChzzk(cid, req.Enabled)
		default:
			respondErr(w, http.StatusBadRequest, "알 수 없는 후원 유형입니다.")
			return
		}

		if updateErr != nil {
			respondErr(w, http.StatusBadGateway, updateErr.Error())
			return
		}

		don, err := fetchDonationsFromChzzk(cid)
		if err != nil {
			core.LogWarn("[BFF] 최신 후원 설정 동기화 실패: %v", err)
			respondErr(w, http.StatusBadGateway, "최신 후원 설정 동기화에 실패했습니다.")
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

func fetchDonationDetailsFromChzzk(channelId string) (*CleanDonationDetails, error) {
	details := &CleanDonationDetails{}
	targets := []struct {
		path string
		dest *any
	}{
		{fmt.Sprintf("/manage/v1/channels/%s/donations/chat-setting", channelId), &details.Chat},
		{fmt.Sprintf("/manage/v1/channels/%s/donations/video-setting", channelId), &details.Video},
		{fmt.Sprintf("/manage/v1/channels/%s/donations/mission/setting", channelId), &details.Mission},
		{fmt.Sprintf("/manage/v1/channels/%s/donations/subscription-alert-setting", channelId), &details.Subscription},
	}

	var wg sync.WaitGroup
	for _, t := range targets {
		wg.Add(1)
		go func(path string, dest *any) {
			defer wg.Done()
			status, data, err := callChzzk("GET", path, nil, true)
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
	return details, nil
}

func handleChzzkDonationDetailsGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireDonationChannel(w, r)
	if !ok {
		return
	}
	details, err := fetchDonationDetailsFromChzzk(cid)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, details)
}

func respondRawJSON(w http.ResponseWriter, data []byte) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || !json.Valid(trimmed) {
		respondOK(w, map[string]any{})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendBytes(w, trimmed, http.StatusOK, "application/json; charset=utf-8")
}

func readDonationDetailUpdate(w http.ResponseWriter, r *http.Request) (string, map[string]any, bool) {
	cid, ok := requireDonationChannel(w, r)
	var body map[string]any
	if !ok || !bindJSON(w, r, &body) {
		return "", nil, false
	}
	return cid, body, true
}

func handleChzzkDonationDetailChatPut(w http.ResponseWriter, r *http.Request) {
	cid, body, ok := readDonationDetailUpdate(w, r)
	if !ok {
		return
	}

	if exp, ok := body["exposureDonationAmount"]; ok {
		expPath := fmt.Sprintf("/manage/v1/channels/%s/donations/chat-setting/exposure_amount", cid)
		expBody, _ := json.Marshal(map[string]any{"exposureDonationAmount": exp})
		status, _, err := callChzzk("PUT", expPath, expBody, true)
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
	status, data, err := mergeChzzkSettingMap(r.Context(), http.MethodPut, chatPath, body)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "채팅 후원 조건 저장 실패")
		return
	}

	if activeVal, ok := body["donationActive"].(bool); ok {
		_ = updateDonationActiveOnChzzk(cid, "CHAT", activeVal)
	}

	respondRawJSON(w, data)
}

func handleChzzkDonationDetailVideoPut(w http.ResponseWriter, r *http.Request) {
	cid, body, ok := readDonationDetailUpdate(w, r)
	if !ok {
		return
	}

	videoPath := fmt.Sprintf("/manage/v1/channels/%s/donations/video-setting", cid)
	status, data, err := mergeChzzkSettingMap(r.Context(), http.MethodPut, videoPath, body)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "영상 후원 설정 저장 실패")
		return
	}

	if activeVal, ok := body["donationActive"].(bool); ok {
		_ = updateDonationActiveOnChzzk(cid, "VIDEO", activeVal)
	}

	respondRawJSON(w, data)
}

func handleChzzkDonationDetailMissionPut(w http.ResponseWriter, r *http.Request) {
	cid, body, ok := readDonationDetailUpdate(w, r)
	if !ok {
		return
	}
	body["channelId"] = cid

	missionPath := fmt.Sprintf("/manage/v1/channels/%s/donations/mission/setting", cid)
	status, data, err := mergeChzzkSettingMap(r.Context(), http.MethodPut, missionPath, body)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "미션 후원 설정 저장 실패")
		return
	}

	if activeVal, ok := body["donationActive"].(bool); ok {
		_ = updateDonationActiveOnChzzk(cid, "MISSION", activeVal)
	}

	respondRawJSON(w, data)
}

func handleChzzkDonationDetailSubscriptionPatch(w http.ResponseWriter, r *http.Request) {
	cid, body, ok := readDonationDetailUpdate(w, r)
	if !ok {
		return
	}

	subPath := fmt.Sprintf("/manage/v1/channels/%s/donations/subscription-alert-setting", cid)
	status, data, err := mergeChzzkSettingMap(r.Context(), http.MethodPatch, subPath, body)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "구독 알림 설정 저장 실패")
		return
	}

	respondRawJSON(w, data)
}

func activeChannelSession(w http.ResponseWriter, r *http.Request) (string, core.PartyRequest, func() bool) {
	cid, request, current := captureActiveChannelSession(w, r)
	if request == nil {
		return "", nil, nil
	}
	return cid, request, func() bool { return requireCurrentChannelSession(w, current) }
}

// captureActiveChannelSession returns a side-effect-free guard, safe to use for queued events.
func captureActiveChannelSession(w http.ResponseWriter, r *http.Request) (string, core.PartyRequest, func() bool) {
	cid, ok := requireDonationChannel(w, r)
	if !ok {
		return "", nil, nil
	}
	request, current := partySession(cid)
	if !requireCurrentChannelSession(w, current) {
		return "", nil, nil
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-ChzzkDock-Channel", cid)
	return cid, request, current
}

func requireCurrentChannelSession(w http.ResponseWriter, current func() bool) bool {
	if !current() {
		respondChannelSessionChanged(w)
		return false
	}
	return true
}

func respondChannelSessionChanged(w http.ResponseWriter) {
	respondErr(w, http.StatusConflict, "계정이 변경되었습니다. 다시 확인해 주세요.")
}

// Preserve the local summaryList schema; reject upstream rows outside the requested month.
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

func handleChzzkRevenueSummaryGet(w http.ResponseWriter, r *http.Request) {
	cid, request, current := activeChannelSession(w, r)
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
type CleanStreamingUrls struct {
	ChatUrl        string `json:"chatUrl,omitempty"`
	DonationUrl    string `json:"donationUrl,omitempty"`
	VideoUrl       string `json:"videoUrl,omitempty"`
	MissionUrl     string `json:"missionUrl,omitempty"`
	PartyAmountUrl string `json:"partyAmountUrl,omitempty"`
	PartyTickerUrl string `json:"partyTickerUrl,omitempty"`
	GiftUrl        string `json:"giftUrl,omitempty"`
	ShopUrl        string `json:"shopUrl,omitempty"`
}

// CleanStreamingInfo: 스트림 키 + 8대 위젯 URL 통합
type CleanStreamingInfo struct {
	StreamKey          string `json:"streamKey"`
	StreamUrl          string `json:"streamUrl,omitempty"`
	CleanStreamingUrls        // 임베딩
}

func fetchStreamingRawFromChzzk(channelId string) (*CleanStreamingInfo, error) {
	path := fmt.Sprintf("/manage/v1/channels/%s/streaming-info", channelId)
	status, data, err := callChzzk("GET", path, nil, true)
	if err != nil || status != http.StatusOK {
		return nil, fmt.Errorf("스트리밍 정보 조회 실패 (status: %d)", status)
	}
	var raw struct {
		Content struct {
			StreamKey                       string `json:"streamKey"`
			StreamUrl                       string `json:"streamUrl"`
			ChatSourceHash                  string `json:"chatSourceHash"`
			DonationSessionIOChannelId      string `json:"donationSessionIOChannelId"`
			VideoSessionIOChannelId         string `json:"videoSessionIOChannelId"`
			MissionSessionIOChannelId       string `json:"missionSessionIOChannelId"`
			PartyDonationSessionIOChannelId string `json:"partyDonationSessionIOChannelId"`
			GiftSessionIOChannelId          string `json:"giftSessionIOChannelId"`
			StreamerShopSessionIOChannelId  string `json:"streamerShopSessionIOChannelId"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}

	c := raw.Content
	info := &CleanStreamingInfo{
		StreamKey: c.StreamKey,
		StreamUrl: c.StreamUrl,
	}
	if c.ChatSourceHash != "" {
		info.ChatUrl = "https://chzzk.naver.com/chat/" + c.ChatSourceHash
	}
	if c.DonationSessionIOChannelId != "" {
		info.DonationUrl = "https://chzzk.naver.com/donation/" + c.DonationSessionIOChannelId
	}
	if c.VideoSessionIOChannelId != "" {
		info.VideoUrl = "https://chzzk.naver.com/video-donation/" + c.VideoSessionIOChannelId
	}
	if c.MissionSessionIOChannelId != "" {
		info.MissionUrl = "https://chzzk.naver.com/mission-donation/" + c.MissionSessionIOChannelId
	}
	if c.PartyDonationSessionIOChannelId != "" {
		info.PartyAmountUrl = "https://chzzk.naver.com/party-donation/amount/" + c.PartyDonationSessionIOChannelId
		info.PartyTickerUrl = "https://chzzk.naver.com/party-donation/ticker/" + c.PartyDonationSessionIOChannelId
	}
	if c.GiftSessionIOChannelId != "" {
		info.GiftUrl = "https://chzzk.naver.com/gift-effect/" + c.GiftSessionIOChannelId
	}
	if c.StreamerShopSessionIOChannelId != "" {
		info.ShopUrl = "https://chzzk.naver.com/product-purchase/" + c.StreamerShopSessionIOChannelId
	}

	return info, nil
}

func handleChzzkStreamingUrlsGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	info, err := fetchStreamingRawFromChzzk(cid)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, info)
}

func reissueStreamKeyOnChzzk(channelId string) (string, error) {
	path := fmt.Sprintf("/manage/v1/channels/%s/streams/change-key", channelId)
	status, data, err := callChzzk("PUT", path, nil, true)
	if err != nil || status != http.StatusOK {
		return "", fmt.Errorf("스트림 키 재발급 실패 (status: %d)", status)
	}
	var raw struct {
		Content struct {
			StreamKey string `json:"streamKey"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return "", err
	}
	return raw.Content.StreamKey, nil
}

func handleChzzkStreamKeyPut(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	newKey, err := reissueStreamKeyOnChzzk(cid)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, map[string]string{"streamKey": newKey})
}

var donationTestEndpointByType = map[string]string{
	"chat":    "donation-test",
	"video":   "video-donation-test",
	"mission": "mission-donation-test",
	"party":   "party-donation-test",
}

func handleChzzkDonationTestPost(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	var req struct {
		Type string `json:"type"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondErr(w, http.StatusBadRequest, "잘못된 요청 형식입니다.")
		return
	}
	endpoint, ok := donationTestEndpointByType[strings.TrimSpace(req.Type)]
	if !ok {
		respondErr(w, http.StatusBadRequest, "지원하지 않는 테스트 알림 유형입니다.")
		return
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/chats/%s", cid, endpoint)
	status, _, err := callChzzk("POST", path, nil, true)
	if err != nil || status < 200 || status >= 300 {
		respondErr(w, http.StatusBadGateway, fmt.Sprintf("테스트 알림 발송 실패 (status: %d)", status))
		return
	}
	respondOK(w, map[string]string{"type": req.Type})
}

// 채널 프로필

func fetchChannelProfileFromChzzk(channelId string) (*CleanChannelProfile, error) {
	path := fmt.Sprintf("/service/v1/channels/%s", channelId)
	status, data, err := callChzzk("GET", path, nil, false)
	if err != nil || status != http.StatusOK {
		return nil, fmt.Errorf("채널 프로필 조회 실패 (status: %d)", status)
	}

	var raw struct {
		Content struct {
			ChannelID                string `json:"channelId"`
			ChannelName              string `json:"channelName"`
			ChannelImageURL          string `json:"channelImageUrl"`
			FollowerCount            int    `json:"followerCount"`
			OpenLive                 bool   `json:"openLive"`
			SubscriptionAvailability bool   `json:"subscriptionAvailability"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("채널 프로필 파싱 실패: %w", err)
	}

	return &CleanChannelProfile{
		ChannelID:             raw.Content.ChannelID,
		Nickname:              raw.Content.ChannelName,
		ProfileImageURL:       raw.Content.ChannelImageURL,
		FollowerCount:         raw.Content.FollowerCount,
		IsLive:                raw.Content.OpenLive,
		SubscriptionAvailable: raw.Content.SubscriptionAvailability,
	}, nil
}

func handleChzzkProfileGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	profile, err := fetchChannelProfileFromChzzk(cid)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, profile)
}

func handleChzzkLiveStatusGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	liveStatus, err := fetchLiveStatusForDisplay(r.Context(), cid)
	if err != nil {
		core.LogWarn("[BFF] 치지직 라이브 상태 조회 실패: %v", err)
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, liveStatus)
}

func handleChzzkUserStatusGet(w http.ResponseWriter, r *http.Request) {
	_, revision := dockAccountSnapshot()
	cfg := core.LoadConfig()
	if cfg.NidAut == "" || cfg.NidSes == "" {
		respondOK(w, map[string]any{
			"loggedIn": false,
		})
		return
	}
	cid, cname, avatar, ok := fetchSessionUserStatus(cfg.NidAut, cfg.NidSes)
	if !ok {
		respondOK(w, map[string]any{
			"loggedIn": false,
		})
		return
	}
	if !cacheVerifiedChannel(cfg, revision, cid) {
		respondErr(w, http.StatusConflict, "계정이 변경되었습니다.")
		return
	}
	respondOK(w, map[string]any{
		"loggedIn":        true,
		"channelId":       cid,
		"nickname":        cname,
		"profileImageUrl": avatar,
	})
}

// 프론트엔드 기동 시 단 1회 왕복으로 인증 상태, 서버 설정 마스크, 세션 목록, 채널 프로필을 일괄 제공
func handleChzzkSessionBootstrap(w http.ResponseWriter, r *http.Request) {
	_, revision := dockAccountSnapshot()
	core.InvalidateConfigCache()
	cfg := core.LoadConfig()
	configMap := buildMaskedConfigResponse(cfg)

	views := buildSessionViews(cfg)

	loggedIn := false
	channelID := ""
	channelName := ""
	profileImageURL := ""
	var subscriptionAvailable *bool

	if len(views) > 0 && !views[0].Expired && views[0].ChannelID != "" {
		loggedIn = true
		channelID = views[0].ChannelID
		channelName = views[0].ChannelName
		profileImageURL = views[0].ProfileImageURL
		subscriptionAvailable = views[0].SubscriptionAvailable
	} else if cfg.NidAut != "" && cfg.NidSes != "" {
		cid, cname, avatar, ok := fetchSessionUserStatus(cfg.NidAut, cfg.NidSes)
		if ok {
			loggedIn = true
			channelID = cid
			channelName = cname
			profileImageURL = avatar
		}
	}

	if loggedIn && channelID != "" && !cacheVerifiedChannel(cfg, revision, channelID) {
		respondErr(w, http.StatusConflict, "계정이 변경되었습니다.")
		return
	}

	if loggedIn && (channelName == "" || profileImageURL == "") && channelID != "" {
		if prof, err := fetchChannelProfileFromChzzk(channelID); err == nil && prof != nil {
			if channelName == "" {
				channelName = prof.Nickname
			}
			if profileImageURL == "" {
				profileImageURL = prof.ProfileImageURL
			}
			if subscriptionAvailable == nil {
				sa := prof.SubscriptionAvailable
				subscriptionAvailable = &sa
			}
		}
	}

	if !tagDockSessionList(views, cfg) {
		respondErr(w, http.StatusConflict, "계정 목록이 변경되었습니다.")
		return
	}
	resp := map[string]any{
		"loggedIn":        loggedIn,
		"channelId":       channelID,
		"nickname":        channelName,
		"profileImageUrl": profileImageURL,
		"config":          configMap,
		"sessions":        views,
	}
	if subscriptionAvailable != nil {
		resp["subscriptionAvailable"] = *subscriptionAvailable
	}
	respondOK(w, resp)
}

type chatRulePatch struct {
	ChatAvailableGroup            *string `json:"chatAvailableGroup"`
	MinFollowerMinute             *int    `json:"minFollowerMinute"`
	AllowSubscriberInFollowerMode *bool   `json:"allowSubscriberInFollowerMode"`
}

func readChatRule(ctx context.Context, request core.PartyRequest, path string) (CleanChatRule, map[string]json.RawMessage, error) {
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

func handleChzzkChatRuleGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireDonationChannel(w, r)
	if !ok {
		return
	}
	request, current := partySession(cid)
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
var chatRuleMu sync.Mutex

func handleChzzkChatRulePut(w http.ResponseWriter, r *http.Request) {
	var patch chatRulePatch
	if !bindJSON(w, r, &patch) {
		return
	}
	if patch.ChatAvailableGroup == nil && patch.MinFollowerMinute == nil && patch.AllowSubscriberInFollowerMode == nil {
		respondErr(w, http.StatusBadRequest, "변경할 채팅 설정이 없습니다.")
		return
	}
	chatRuleMu.Lock()
	defer chatRuleMu.Unlock()
	cid, ok := requireDonationChannel(w, r)
	if !ok {
		return
	}
	request, current := partySession(cid)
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
	broadcastDockEvent("chat-rule", string(event))
	respondOK(w, rule)
}

var broadcastSettingsMu sync.Mutex
var broadcastSettingsEpoch = fmt.Sprintf("%d", time.Now().UnixNano())
var broadcastSettingsSequence uint64
var broadcastSettingsRevision = broadcastSettingsEpoch + ":0"
var broadcastSettingsAccountGeneration uint64

// Calls must hold broadcastSettingsMu. Retain the existing opaque epoch:sequence wire format.
func advanceBroadcastSettingsRevision() {
	broadcastSettingsSequence++
	broadcastSettingsRevision = fmt.Sprintf("%s:%d", broadcastSettingsEpoch, broadcastSettingsSequence)
}

type broadcastChannelSession struct {
	channel    string
	generation uint64
	request    core.PartyRequest
	current    func() bool
}

func captureBroadcastChannelSession(w http.ResponseWriter, r *http.Request) (broadcastChannelSession, bool) {
	dockAccountMu.RLock()
	defer dockAccountMu.RUnlock()
	if !requireCurrentChannelSession(w, func() bool { return !dockLoginPending() }) {
		return broadcastChannelSession{}, false
	}
	cid, request, current := captureActiveChannelSession(w, r)
	if request == nil {
		return broadcastChannelSession{}, false
	}
	_, generation := dockAccountSnapshot()
	return broadcastChannelSession{
		channel: cid, generation: generation, request: request,
		current: func() bool { return !dockLoginPending() && current() },
	}, true
}

func (s broadcastChannelSession) prepare(w http.ResponseWriter) bool {
	if !requireCurrentChannelSession(w, s.current) {
		return false
	}
	// An A → B → A switch also invalidates a pre-switch draft revision.
	if broadcastSettingsAccountGeneration != s.generation {
		broadcastSettingsAccountGeneration = s.generation
		advanceBroadcastSettingsRevision()
	}
	return true
}

func (s broadcastChannelSession) call(w http.ResponseWriter, ctx context.Context, method string, payload []byte) (int, []byte, error, bool) {
	if !requireCurrentChannelSession(w, s.current) {
		return 0, nil, nil, false
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/live-setting/normal", s.channel)
	var body io.Reader
	contentType := ""
	if len(payload) > 0 {
		body, contentType = bytes.NewReader(payload), "application/json"
	}
	status, data, err := s.request(ctx, method, path, body, contentType)
	return status, data, err, requireCurrentChannelSession(w, s.current)
}

func handleChzzkBroadcastGet(w http.ResponseWriter, r *http.Request) {
	session, ok := captureBroadcastChannelSession(w, r)
	if !ok {
		return
	}
	serveChzzkBroadcastGet(w, r, session)
}

func serveChzzkBroadcastGet(w http.ResponseWriter, r *http.Request, session broadcastChannelSession) {
	broadcastSettingsMu.Lock()
	defer broadcastSettingsMu.Unlock()
	if !session.prepare(w) {
		return
	}
	status, data, err, current := session.call(w, r.Context(), http.MethodGet, nil)
	if !current {
		return
	}
	var raw struct {
		Content json.RawMessage `json:"content"`
	}
	var settings struct {
		DefaultLiveTitle *string `json:"defaultLiveTitle"`
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &raw) != nil ||
		json.Unmarshal(raw.Content, &settings) != nil || settings.DefaultLiveTitle == nil {
		respondErr(w, http.StatusBadGateway, "방송 설정 조회 실패")
		return
	}
	if !requireCurrentChannelSession(w, session.current) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-ChzzkDock-Revision", broadcastSettingsRevision)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw.Content)
}

func broadcastLiveSettingsEvent(sentBody, respData []byte, requestID, revision, channelID string) {
	broadcastLiveSettingsEventForSession(sentBody, respData, requestID, revision, channelID, nil)
}

func broadcastLiveSettingsEventForSession(sentBody, respData []byte, requestID, revision, channelID string, current func() bool) {
	merged := make(map[string]any)
	_ = json.Unmarshal(sentBody, &merged)
	var res struct {
		Content map[string]any `json:"content"`
	}
	if json.Unmarshal(respData, &res) == nil && len(res.Content) > 0 {
		for k, v := range res.Content {
			merged[k] = v
		}
	}
	if len(requestID) > 0 && len(requestID) <= 128 {
		merged["_dockRequestId"] = requestID
	}
	merged["_dockRevision"] = revision
	merged["_dockChannelId"] = channelID
	if b, err := json.Marshal(merged); err == nil {
		sendDockEvent(dockEvent{name: "broadcast-updated", data: string(b), current: current})
	}
}

func handleChzzkBroadcastPut(w http.ResponseWriter, r *http.Request) {
	session, ok := captureBroadcastChannelSession(w, r)
	if !ok {
		return
	}
	serveChzzkBroadcastPut(w, r, session)
}

func serveChzzkBroadcastPut(w http.ResponseWriter, r *http.Request, session broadcastChannelSession) {
	broadcastSettingsMu.Lock()
	defer broadcastSettingsMu.Unlock()
	if !session.prepare(w) {
		return
	}
	if revision := r.Header.Get("X-ChzzkDock-Revision"); revision != "" && revision != broadcastSettingsRevision {
		respondErr(w, http.StatusConflict, "다른 독에서 방송 설정을 변경했습니다. 확인 후 다시 적용해 주세요.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			respondErr(w, http.StatusRequestEntityTooLarge, "요청 바디가 너무 큽니다.")
			return
		}
		respondErr(w, http.StatusBadRequest, "요청 바디 읽기 실패")
		return
	}
	status, data, err, current := session.call(w, r.Context(), http.MethodPut, body)
	if !current {
		return
	}
	if err != nil || status != http.StatusOK {
		// [드롭스 Fallback 자동 복구] 치지직이 드롭스 관련 에러를 반환한 경우,
		// dropsCampaignNo를 null로 변경하여 즉시 1회 자동 재시도
		if strings.Contains(string(data), "드롭스") {
			var retryPayload map[string]any
			if jErr := json.Unmarshal(body, &retryPayload); jErr == nil {
				retryPayload["dropsCampaignNo"] = nil
				retryBody, _ := json.Marshal(retryPayload)
				retryStatus, retryData, retryErr, current := session.call(w, r.Context(), http.MethodPut, retryBody)
				if !current {
					return
				}
				if retryErr == nil && retryStatus == http.StatusOK {
					core.LogInfo("[BFF] Broadcast PUT 드롭스 에러 감지 -> dropsCampaignNo: null 자동 복구 성공")
					finishBroadcastSettingsPut(w, r, session, retryBody, retryData, "drops_disabled")
					return
				}
			}
		}

		msg := "방송 설정 저장 실패"
		if len(data) > 0 {
			var errRes struct {
				Message string `json:"message"`
			}
			if jErr := json.Unmarshal(data, &errRes); jErr == nil && errRes.Message != "" {
				msg = errRes.Message
			}
		}
		summary := strings.TrimSpace(string(data))
		if len(summary) > 120 {
			summary = summary[:120] + "..."
		}
		core.LogWarn("[BFF] Broadcast PUT failed (status %d): %s (err: %v)", status, summary, err)
		respondErr(w, http.StatusBadGateway, msg)
		return
	}
	finishBroadcastSettingsPut(w, r, session, body, data, "")
}

func finishBroadcastSettingsPut(w http.ResponseWriter, r *http.Request, session broadcastChannelSession, body, data []byte, fallback string) {
	// Don't hold the account lock across network requests. Only the local commit
	// and queueing must be atomic with respect to account switches.
	dockAccountMu.RLock()
	if !session.current() {
		dockAccountMu.RUnlock()
		respondChannelSessionChanged(w)
		return
	}
	advanceBroadcastSettingsRevision()
	revision := broadcastSettingsRevision
	broadcastLiveSettingsEventForSession(body, data, r.Header.Get("X-ChzzkDock-Request-ID"), revision, session.channel, session.current)
	dockAccountMu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-ChzzkDock-Revision", revision)
	if fallback != "" {
		w.Header().Set("X-ChzzkDock-Fallback", fallback)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

var categoryAliases = map[string]string{
	"롤":                 "리그 오브 레전드",
	"lol":               "리그 오브 레전드",
	"리그":                "리그 오브 레전드",
	"league":            "리그 오브 레전드",
	"league of legends": "리그 오브 레전드",
	"leagueoflegends":   "리그 오브 레전드",
	"리그오브레전드":           "리그 오브 레전드",
	"배그":                "PUBG: 배틀그라운드",
	"pubg":              "PUBG: 배틀그라운드",
	"배틀그라운드":            "PUBG: 배틀그라운드",
	"옵치":                "오버워치",
	"옵치2":               "오버워치 2",
	"오버워치2":             "오버워치 2",
	"overwatch":         "오버워치",
	"로아":                "로스트아크",
	"lostark":           "로스트아크",
	"lost ark":          "로스트아크",
	"로스트아크":             "로스트아크",
	"발로":                "발로란트",
	"발로란트":              "발로란트",
	"valorant":          "발로란트",
	"저챗":                "Talk",
	"저스트채팅":             "Talk",
	"토크":                "Talk",
	"소통":                "Talk",
	"chat":              "Talk",
	"talk":              "Talk",
	"마크":                "마인크래프트",
	"minecraft":         "마인크래프트",
	"마인크래프트":            "마인크래프트",
	"멮":                 "메이플스토리",
	"메플":                "메이플스토리",
	"메이플":               "메이플스토리",
	"메이플스토리":            "메이플스토리",
	"maplestory":        "메이플스토리",
	"던파":                "던전앤파이터",
	"dnf":               "던전앤파이터",
	"던전앤파이터":            "던전앤파이터",
	"스타":                "스타크래프트",
	"starcraft":         "스타크래프트",
	"스타크래프트":            "스타크래프트",
	"에펙":                "Apex 레전드",
	"apex":              "Apex 레전드",
	"apex레전드":           "Apex 레전드",
	"철권":                "철권",
	"철권8":               "철권 8",
	"tekken":            "철권",
	"몬헌":                "몬스터 헌터",
	"몬스터헌터":             "몬스터 헌터",
	"원신":                "원신",
	"genshin":           "원신",
	"붕스":                "붕괴: 스타레일",
	"스타레일":              "붕괴: 스타레일",
	"붕괴스타레일":            "붕괴: 스타레일",
	"블아":                "블루 아카이브",
	"블루아카":              "블루 아카이브",
	"블루아카이브":            "블루 아카이브",
	"명조":                "명조: 워더링 웨이브",
	"팰월드":               "팰월드",
	"palworld":          "팰월드",
	"스팀":                "스팀",
	"dub":               "더브 나이트 라이브",
	"dub night live":    "더브 나이트 라이브",
}

type CleanCategory struct {
	CategoryType        string `json:"categoryType"`
	CategoryID          string `json:"categoryId"`
	CategoryValue       string `json:"categoryValue"`
	PosterImageURL      string `json:"posterImageUrl"`
	DropsCampaignNo     *int   `json:"dropsCampaignNo"`
	OpenLiveCount       int    `json:"openLiveCount"`
	ConcurrentUserCount int    `json:"concurrentUserCount"`
}

type categoryStatEntry struct {
	OpenLiveCount       int
	ConcurrentUserCount int
	fetchedAt           time.Time
}

var (
	catStatsMu    sync.RWMutex
	catStatsCache = make(map[string]categoryStatEntry)
)

const categoryStatTTL = 10 * time.Second

func rememberCategoryStatsFromList(list []CleanCategory) {
	now := time.Now()
	catStatsMu.Lock()
	for id, entry := range catStatsCache {
		if now.Sub(entry.fetchedAt) > categoryStatTTL {
			delete(catStatsCache, id)
		}
	}
	for _, c := range list {
		if c.CategoryID == "" {
			continue
		}
		catStatsCache[c.CategoryID] = categoryStatEntry{
			OpenLiveCount:       c.OpenLiveCount,
			ConcurrentUserCount: c.ConcurrentUserCount,
			fetchedAt:           now,
		}
	}
	catStatsMu.Unlock()
}

func getCachedCategoryStat(catID string) (categoryStatEntry, bool) {
	if catID == "" {
		return categoryStatEntry{}, false
	}
	catStatsMu.RLock()
	entry, ok := catStatsCache[catID]
	catStatsMu.RUnlock()
	if !ok {
		return categoryStatEntry{}, false
	}
	if time.Since(entry.fetchedAt) > categoryStatTTL {
		catStatsMu.Lock()
		if cur, exists := catStatsCache[catID]; exists && time.Since(cur.fetchedAt) > categoryStatTTL {
			delete(catStatsCache, catID)
		}
		catStatsMu.Unlock()
		return categoryStatEntry{}, false
	}
	return entry, true
}

func fetchCategoryInfoStat(ctx context.Context, catType, catID string) (categoryStatEntry, bool) {
	catType = strings.TrimSpace(catType)
	catID = strings.TrimSpace(catID)
	if catType == "" || catID == "" || strings.Contains(catType, "/") || strings.Contains(catID, "/") {
		return categoryStatEntry{}, false
	}
	if cached, ok := getCachedCategoryStat(catID); ok {
		return cached, true
	}
	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	path := fmt.Sprintf("/service/v1/categories/%s/%s/info", url.PathEscape(catType), url.PathEscape(catID))
	status, data, err := callChzzkCtx(reqCtx, "GET", path, nil, false)
	if err != nil || status != http.StatusOK {
		return categoryStatEntry{}, false
	}
	var res struct {
		Content struct {
			OpenLiveCount       int `json:"openLiveCount"`
			ConcurrentUserCount int `json:"concurrentUserCount"`
		} `json:"content"`
	}
	if json.Unmarshal(data, &res) != nil {
		return categoryStatEntry{}, false
	}
	entry := categoryStatEntry{
		OpenLiveCount:       res.Content.OpenLiveCount,
		ConcurrentUserCount: res.Content.ConcurrentUserCount,
		fetchedAt:           time.Now(),
	}
	catStatsMu.Lock()
	catStatsCache[catID] = entry
	catStatsMu.Unlock()
	return entry, true
}

const (
	chzzkRecommendedCategoriesPath = "/service/v1/categories/live?size=50"
	chzzkRecommendedCategoriesURL  = "https://api.chzzk.naver.com" + chzzkRecommendedCategoriesPath
)

func loadRecommendedCategories(ctx context.Context) ([]CleanCategory, []byte, error) {
	targetURL := chzzkRecommendedCategoriesURL
	if cached, found := core.GetCachedApiResponse("GET", targetURL); found {
		var cachedRes struct {
			Categories []CleanCategory `json:"categories"`
		}
		if json.Unmarshal(cached.Body, &cachedRes) == nil && len(cachedRes.Categories) > 0 {
			return cachedRes.Categories, cached.Body, nil
		}
	}

	status, data, err := callChzzkCtx(ctx, "GET", chzzkRecommendedCategoriesPath, nil, false)
	if err != nil || status != http.StatusOK {
		return nil, nil, fmt.Errorf("치지직 API 응답 실패")
	}

	var apiRes struct {
		Content struct {
			Data []struct {
				CategoryType        string `json:"categoryType"`
				CategoryID          string `json:"categoryId"`
				CategoryValue       string `json:"categoryValue"`
				PosterImageURL      string `json:"posterImageUrl"`
				DropsCampaignNos    []int  `json:"dropsCampaignNos"`
				OpenLiveCount       int    `json:"openLiveCount"`
				ConcurrentUserCount int    `json:"concurrentUserCount"`
			} `json:"data"`
		} `json:"content"`
	}

	if err := json.Unmarshal(data, &apiRes); err != nil {
		return nil, nil, fmt.Errorf("응답 파싱 실패")
	}

	cleaned := make([]CleanCategory, 0, len(apiRes.Content.Data))
	for _, item := range apiRes.Content.Data {
		var drops *int
		if len(item.DropsCampaignNos) > 0 {
			drops = &item.DropsCampaignNos[0]
		}
		catVal := item.CategoryValue
		if catVal == "" {
			catVal = item.CategoryID
		}
		cleaned = append(cleaned, CleanCategory{
			CategoryType:        item.CategoryType,
			CategoryID:          item.CategoryID,
			CategoryValue:       catVal,
			PosterImageURL:      item.PosterImageURL,
			DropsCampaignNo:     drops,
			OpenLiveCount:       item.OpenLiveCount,
			ConcurrentUserCount: item.ConcurrentUserCount,
		})
	}
	rememberCategoryStatsFromList(cleaned)

	respData := map[string]any{"code": 200, "categories": cleaned}
	b, _ := json.Marshal(respData)
	if len(b) > 0 {
		core.SetCachedApiResponse("GET", targetURL, b, http.StatusOK, "application/json")
	}
	return cleaned, b, nil
}

// 카테고리 검색 결과에 별칭과 시청자·방송 수를 보강한다.
func handleChzzkCategoriesSearchGet(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("keyword"))
	if q == "" {
		q = strings.TrimSpace(r.URL.Query().Get("query"))
	}
	if q == "" {
		respondOK(w, []any{})
		return
	}
	qLower := strings.ToLower(q)
	if target, exists := categoryAliases[qLower]; exists {
		q = target
	}
	sizeVal, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("size")))
	if err != nil || sizeVal < 1 || sizeVal > 100 {
		sizeVal = 30
	}
	path := fmt.Sprintf("/manage/v1/auto-complete/categories?keyword=%s&size=%d", url.QueryEscape(q), sizeVal)
	status, data, err := callChzzkCtx(r.Context(), "GET", path, nil, false)
	if err != nil || status != http.StatusOK {
		respondErr(w, http.StatusBadGateway, "카테고리 검색 실패")
		return
	}
	var raw struct {
		Content struct {
			Results []map[string]any `json:"results"`
		} `json:"content"`
	}
	if json.Unmarshal(data, &raw) != nil {
		respondOK(w, []any{})
		return
	}

	// Ensure top-50 cache is warm so popular matches get stats with zero extra /info calls.
	_, _, _ = loadRecommendedCategories(r.Context())

	type missingCat struct {
		idx     int
		catType string
		catID   string
	}
	var missing []missingCat
	for i, item := range raw.Content.Results {
		catID, _ := item["categoryId"].(string)
		catType, _ := item["categoryType"].(string)
		if catID == "" {
			continue
		}
		if stat, ok := getCachedCategoryStat(catID); ok {
			item["openLiveCount"] = stat.OpenLiveCount
			item["concurrentUserCount"] = stat.ConcurrentUserCount
		} else if len(missing) < 6 && catType != "" {
			missing = append(missing, missingCat{idx: i, catType: catType, catID: catID})
		}
	}

	if len(missing) > 0 {
		var wg sync.WaitGroup
		var mu sync.Mutex
		for _, m := range missing {
			wg.Add(1)
			go func(target missingCat) {
				defer wg.Done()
				if stat, ok := fetchCategoryInfoStat(r.Context(), target.catType, target.catID); ok {
					mu.Lock()
					raw.Content.Results[target.idx]["openLiveCount"] = stat.OpenLiveCount
					raw.Content.Results[target.idx]["concurrentUserCount"] = stat.ConcurrentUserCount
					mu.Unlock()
				}
			}(m)
		}
		wg.Wait()
	}

	respondOK(w, raw.Content.Results)
}

func handleChzzkCategoriesRecommendedGet(w http.ResponseWriter, r *http.Request) {
	_, cachedBytes, err := loadRecommendedCategories(r.Context())
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	sendBytes(w, cachedBytes, http.StatusOK, "application/json")
}

func handleChzzkCategoriesStatsGet(w http.ResponseWriter, r *http.Request) {
	rawItems := strings.TrimSpace(r.URL.Query().Get("items"))
	if rawItems == "" {
		respondOK(w, map[string]any{"code": 200, "stats": map[string]any{}})
		return
	}
	_, _, _ = loadRecommendedCategories(r.Context())

	parts := strings.Split(rawItems, ",")
	if len(parts) > 10 {
		parts = parts[:10]
	}
	stats := make(map[string]map[string]int, len(parts))
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, part := range parts {
		catType, catID, ok := strings.Cut(strings.TrimSpace(part), ":")
		if !ok || catType == "" || catID == "" {
			continue
		}
		wg.Add(1)
		go func(t, id string) {
			defer wg.Done()
			if st, found := fetchCategoryInfoStat(r.Context(), t, id); found {
				mu.Lock()
				stats[id] = map[string]int{
					"openLiveCount":       st.OpenLiveCount,
					"concurrentUserCount": st.ConcurrentUserCount,
				}
				mu.Unlock()
			}
		}(catType, catID)
	}
	wg.Wait()
	respondOK(w, map[string]any{"code": 200, "stats": stats})
}

func handleChzzkWatchPartiesGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/watch-parties", cid)
	status, data, err := callChzzkCtx(r.Context(), "GET", path, nil, true)
	if err != nil || status != http.StatusOK {
		core.LogWarn("[WatchParty] 같이보기 목록 조회 실패 (channel=%s, status=%d, err=%v)", cid, status, err)
		respondErr(w, http.StatusBadGateway, "같이보기 목록 조회 실패")
		return
	}
	var raw struct {
		Content struct {
			WatchParties []json.RawMessage `json:"watchParties"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		core.LogWarn("[WatchParty] 같이보기 목록 응답 파싱 실패 (channel=%s, err=%v)", cid, err)
		respondErr(w, http.StatusBadGateway, "같이보기 목록 응답 파싱 실패")
		return
	}
	if raw.Content.WatchParties == nil {
		raw.Content.WatchParties = []json.RawMessage{}
	}
	respondOK(w, map[string]any{"watchParties": raw.Content.WatchParties})
}

type CleanDropsCampaign struct {
	CampaignNo     int64  `json:"campaignNo"`
	CampaignName   string `json:"campaignName"`
	CategoryType   string `json:"categoryType"`
	CategoryID     string `json:"categoryId"`
	CategoryValue  string `json:"categoryValue"`
	PosterImageURL string `json:"posterImageUrl,omitempty"`
}

func handleChzzkDropsCampaignsGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/drops/campaigns", cid)
	status, data, err := callChzzkCtx(r.Context(), "GET", path, nil, true)
	if err != nil || status != http.StatusOK {
		respondOK(w, []any{})
		return
	}
	var raw struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(data, &raw) != nil || len(raw.Content) == 0 || string(raw.Content) == "null" {
		respondOK(w, []any{})
		return
	}

	type rawCampaign struct {
		CampaignNo     int64  `json:"campaignNo"`
		CampaignName   string `json:"campaignName"`
		CategoryType   string `json:"categoryType"`
		CategoryID     string `json:"categoryId"`
		CategoryValue  string `json:"categoryValue"`
		PosterImageURL string `json:"posterImageUrl"`
		ImageURL       string `json:"imageUrl"`
		Category       *struct {
			CategoryType   string `json:"categoryType"`
			CategoryID     string `json:"categoryId"`
			CategoryValue  string `json:"categoryValue"`
			PosterImageURL string `json:"posterImageUrl"`
		} `json:"category"`
	}

	var list []rawCampaign
	var obj struct {
		CampaignList []rawCampaign `json:"campaignList"`
	}
	if json.Unmarshal(raw.Content, &obj) == nil && obj.CampaignList != nil {
		list = obj.CampaignList
	} else {
		_ = json.Unmarshal(raw.Content, &list)
	}

	// 이미 캐시된 인기 카테고리 포스터가 있으면 추가 HTTP 호출 없이 재활용
	posterByCat := map[string]string{}
	if cached, found := core.GetCachedApiResponse(http.MethodGet, chzzkRecommendedCategoriesURL); found {
		var rec struct {
			Categories []struct {
				CategoryID     string `json:"categoryId"`
				PosterImageURL string `json:"posterImageUrl"`
			} `json:"categories"`
		}
		if json.Unmarshal(cached.Body, &rec) == nil {
			for _, c := range rec.Categories {
				if c.CategoryID != "" && c.PosterImageURL != "" {
					posterByCat[strings.ToLower(c.CategoryID)] = c.PosterImageURL
				}
			}
		}
	}

	seen := make(map[string]bool, len(list))
	cleaned := make([]CleanDropsCampaign, 0, len(list))
	for _, c := range list {
		catID, catVal, catType, poster := c.CategoryID, c.CategoryValue, c.CategoryType, c.PosterImageURL
		if c.Category != nil {
			if catID == "" {
				catID = c.Category.CategoryID
			}
			if catVal == "" {
				catVal = c.Category.CategoryValue
			}
			if catType == "" {
				catType = c.Category.CategoryType
			}
			if poster == "" {
				poster = c.Category.PosterImageURL
			}
		}
		if catID == "" && catVal == "" {
			continue
		}
		if catType == "" {
			catType = "GAME"
		}
		if catVal == "" {
			catVal = catID
		}
		if poster == "" {
			poster = posterByCat[strings.ToLower(catID)]
		}
		if poster == "" {
			poster = c.ImageURL
		}
		dedupeKey := strings.ToLower(strings.TrimSpace(catID))
		if dedupeKey == "" {
			dedupeKey = strings.ToLower(strings.TrimSpace(catVal))
		}
		if seen[dedupeKey] {
			continue
		}
		seen[dedupeKey] = true
		cleaned = append(cleaned, CleanDropsCampaign{
			CampaignNo:     c.CampaignNo,
			CampaignName:   c.CampaignName,
			CategoryType:   catType,
			CategoryID:     catID,
			CategoryValue:  catVal,
			PosterImageURL: poster,
		})
	}
	respondOK(w, cleaned)
}

type dropsRewardItem struct {
	Name          string `json:"name"`
	ImageURL      string `json:"imageUrl"`
	ConditionText string `json:"conditionText"`
}

type dropsMatchResponse struct {
	Supported    bool              `json:"supported"`
	CampaignNo   int64             `json:"campaignNo,omitempty"`
	Title        string            `json:"title,omitempty"`
	LinkURL      string            `json:"linkUrl,omitempty"`
	IsTerminated bool              `json:"isTerminated,omitempty"`
	Rewards      []dropsRewardItem `json:"rewards,omitempty"`
}

func formatDropsConditionText(rawSec int) string {
	if rawSec <= 0 {
		return ""
	}
	min := rawSec / 60
	if rawSec < 60 {
		min = rawSec
	}
	h := min / 60
	m := min % 60
	if h > 0 && m > 0 {
		return fmt.Sprintf("%d시간 %d분 시청", h, m)
	}
	if h > 0 {
		return fmt.Sprintf("%d시간 시청", h)
	}
	return fmt.Sprintf("%d분 시청", m)
}

func handleChzzkDropsMatchGet(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("campaignNo"))
	if q == "" {
		q = strings.TrimSpace(r.URL.Query().Get("category"))
	}
	if q == "" {
		q = strings.TrimSpace(r.URL.Query().Get("categoryId"))
	}
	if q == "" {
		respondOK(w, dropsMatchResponse{Supported: false})
		return
	}

	var matchedCampaignNo int64
	var matchedTitle string

	// 1. 숫자가 전달된 경우: 불필요한 채널 목록 역추적 없이 치지직 공개 상세 API 직통 조회
	if no, err := strconv.ParseInt(q, 10, 64); err == nil && no > 0 {
		matchedCampaignNo = no
	} else {
		// 2. 카테고리 문자열이 전달된 경우의 폴백: 채널 활성 목록에서 카테고리명/ID 대조
		cid := resolveActiveChannelId()
		if cid == "" {
			respondOK(w, dropsMatchResponse{Supported: false})
			return
		}

		listPath := fmt.Sprintf("/manage/v1/channels/%s/drops/campaigns", cid)
		status, data, err := callChzzkCtx(r.Context(), "GET", listPath, nil, true)
		if err == nil && status == http.StatusOK {
			var rawList struct {
				Content struct {
					CampaignList []struct {
						CampaignNo    int64  `json:"campaignNo"`
						CampaignName  string `json:"campaignName"`
						CategoryID    string `json:"categoryId"`
						CategoryValue string `json:"categoryValue"`
						Category      *struct {
							CategoryID    string `json:"categoryId"`
							CategoryValue string `json:"categoryValue"`
						} `json:"category"`
					} `json:"campaignList"`
				} `json:"content"`
			}
			if json.Unmarshal(data, &rawList) == nil {
				qNorm := strings.ToLower(q)
				for _, c := range rawList.Content.CampaignList {
					id := strings.ToLower(strings.TrimSpace(c.CategoryID))
					val := strings.ToLower(strings.TrimSpace(c.CategoryValue))
					if c.Category != nil {
						if id == "" {
							id = strings.ToLower(strings.TrimSpace(c.Category.CategoryID))
						}
						if val == "" {
							val = strings.ToLower(strings.TrimSpace(c.Category.CategoryValue))
						}
					}
					if (id != "" && id == qNorm) || (val != "" && val == qNorm) || strconv.FormatInt(c.CampaignNo, 10) == qNorm {
						matchedCampaignNo = c.CampaignNo
						matchedTitle = c.CampaignName
						break
					}
				}
			}
		}
	}

	if matchedCampaignNo == 0 {
		respondOK(w, dropsMatchResponse{Supported: false})
		return
	}

	detailPath := fmt.Sprintf("/service/v2/drops/campaigns/%d", matchedCampaignNo)
	status, data, err := callChzzkCtx(r.Context(), "GET", detailPath, nil, false)
	if err != nil || status != http.StatusOK {
		detailPath = fmt.Sprintf("/service/v1/drops/campaigns/%d", matchedCampaignNo)
		status, data, err = callChzzkCtx(r.Context(), "GET", detailPath, nil, false)
	}

	res := dropsMatchResponse{
		Supported:  true,
		CampaignNo: matchedCampaignNo,
		Title:      matchedTitle,
	}

	if err == nil && status == http.StatusOK {
		var rawDetail struct {
			Content struct {
				CampaignName string `json:"campaignName"`
				Title        string `json:"title"`
				PCLinkURL    string `json:"pcLinkUrl"`
				State        string `json:"state"`
				RewardList   []struct {
					Title               string `json:"title"`
					ImageURL            string `json:"imageUrl"`
					ConditionForMinutes int    `json:"conditionForMinutes"`
				} `json:"rewardList"`
				Rewards []struct {
					Name           string `json:"name"`
					RewardName     string `json:"rewardName"`
					Title          string `json:"title"`
					ImageURL       string `json:"imageUrl"`
					RewardImageURL string `json:"rewardImageUrl"`
					IconURL        string `json:"iconUrl"`
					Condition      struct {
						ConditionType  string `json:"conditionType"`
						ConditionValue int    `json:"conditionValue"`
					} `json:"condition"`
					Item *struct {
						Name     string `json:"name"`
						ImageURL string `json:"imageUrl"`
					} `json:"item"`
				} `json:"rewards"`
			} `json:"content"`
		}
		if json.Unmarshal(data, &rawDetail) == nil && (rawDetail.Content.Title != "" || rawDetail.Content.CampaignName != "") {
			if rawDetail.Content.Title != "" {
				res.Title = rawDetail.Content.Title
			} else if rawDetail.Content.CampaignName != "" {
				res.Title = rawDetail.Content.CampaignName
			}
			res.LinkURL = rawDetail.Content.PCLinkURL
			res.IsTerminated = rawDetail.Content.State == "TERMINATED"

			if len(rawDetail.Content.RewardList) > 0 {
				for _, r := range rawDetail.Content.RewardList {
					condText := ""
					if r.ConditionForMinutes > 0 {
						condText = formatDropsConditionText(r.ConditionForMinutes * 60)
					}
					res.Rewards = append(res.Rewards, dropsRewardItem{
						Name:          r.Title,
						ImageURL:      r.ImageURL,
						ConditionText: condText,
					})
				}
			} else {
				for _, r := range rawDetail.Content.Rewards {
					name := r.Name
					if name == "" {
						name = r.RewardName
					}
					if name == "" {
						name = r.Title
					}
					if name == "" && r.Item != nil {
						name = r.Item.Name
					}
					img := r.ImageURL
					if img == "" {
						img = r.RewardImageURL
					}
					if img == "" {
						img = r.IconURL
					}
					if img == "" && r.Item != nil {
						img = r.Item.ImageURL
					}
					condText := formatDropsConditionText(r.Condition.ConditionValue)
					res.Rewards = append(res.Rewards, dropsRewardItem{
						Name:          name,
						ImageURL:      img,
						ConditionText: condText,
					})
				}
			}
		}
	}

	respondOK(w, res)
}

// 리모컨 · 파티 · 멤버 채널

var (
	openBrowserFn         = core.OpenBrowser
	partyTokenRegex       = regexp.MustCompile(`^[a-zA-Z0-9_-]{4,128}$`)
	revenueYearMonthRegex = regexp.MustCompile(`^[0-9]{6}$`)
)

func extractChzzkMessage(data []byte, fallback string) string {
	var errRes struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &errRes) == nil && strings.TrimSpace(errRes.Message) != "" {
		return errRes.Message
	}
	return fallback
}

func callChzzkCheckedCtx(ctx context.Context, w http.ResponseWriter, method, path string, bodyBytes []byte, fallbackErr string) (int, []byte, bool) {
	status, data, err := callChzzkCtx(ctx, method, path, bodyBytes, true)
	if err != nil {
		respondErr(w, http.StatusBadGateway, fallbackErr)
		return status, data, false
	}
	if status >= 400 {
		respondErr(w, status, extractChzzkMessage(data, fallbackErr))
		return status, data, false
	}
	return status, data, true
}

func notifyRemoteChange(channel, kind string) {
	active, generation := dockAccountSnapshot()
	if active != channel {
		return
	}
	current := func() bool {
		id, revision := dockAccountSnapshot()
		return id == channel && revision == generation
	}
	if kind == "refresh" {
		remoteHistory.invalidate(remoteHistoryAccount{channel, generation})
	}
	emitRemoteFeed(sendDockEvent, remoteFeedWire{Channel: channel, Kind: kind, Generation: generation, Local: true}, current)
}

func handleChzzkRemoteStateGet(w http.ResponseWriter, r *http.Request) {
	cid, request, current := activeChannelSession(w, r)
	if request == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	// Missing fields must not turn into "alerts on" or a made-up 70% volume.
	type setting struct {
		Active, DonationActive, TtsActive, AlertActive *bool
		TtsVolume, AlertVolume, VideoVolume            *int
	}
	var pause, chat, video, mission, videoSetting setting
	var wg sync.WaitGroup
	var unauthorized int
	var mu sync.Mutex
	fetch := func(name string, dst *setting) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, data, err := request(ctx, http.MethodGet, "/manage/v1/channels/"+cid+"/donations/"+name, nil, "")
			if status == http.StatusUnauthorized {
				mu.Lock()
				unauthorized++
				mu.Unlock()
				return
			}
			var response struct {
				Code    int
				Content setting
			}
			if err == nil && status == http.StatusOK && json.Unmarshal(data, &response) == nil && response.Code == http.StatusOK {
				*dst = response.Content
			}
		}()
	}
	fetch("pause-active", &pause)
	fetch("chat-alert-setting", &chat)
	fetch("video-alert-setting", &video)
	fetch("mission-alert-setting", &mission)
	fetch("video-setting", &videoSetting)
	wg.Wait()
	if !current() {
		return
	}
	if unauthorized == 5 {
		respondErr(w, http.StatusUnauthorized, "네이버 세션이 만료되었습니다.")
		return
	}
	values := map[string]*int{
		"tts": chat.TtsVolume, "chatAlert": chat.AlertVolume,
		"video": video.VideoVolume, "videoAlert": video.AlertVolume, "missionAlert": mission.AlertVolume,
	}
	missing := 0
	for _, volume := range values {
		if volume == nil {
			missing++
		}
	}
	if missing == len(values) && pause.Active == nil && videoSetting.DonationActive == nil {
		respondErr(w, http.StatusBadGateway, "알림 설정을 확인하지 못했습니다.")
		return
	}
	status := http.StatusOK
	if missing > 0 || pause.Active == nil || videoSetting.DonationActive == nil || chat.TtsActive == nil || chat.AlertActive == nil || video.AlertActive == nil || mission.AlertActive == nil {
		status = http.StatusPartialContent
	}
	sendJSON(w, map[string]any{
		"paused": pause.Active, "videoDonationActive": videoSetting.DonationActive,
		"canSendCommands": (core.DonationPauseFields{Active: pause.Active}).CommandBlockReason() == "",
		"volumes":         values, "enabled": map[string]*bool{
			"tts": chat.TtsActive, "chatAlert": chat.AlertActive,
			"videoAlert": video.AlertActive, "missionAlert": mission.AlertActive,
		},
	}, status)
}

func remoteCall(w http.ResponseWriter, r *http.Request, request core.PartyRequest, current func() bool, method, path string, body []byte, fallback string) (json.RawMessage, bool) {
	if !current() {
		return nil, false
	}
	status, data, err := core.RequestManagementJSON(r.Context(), request, method, path, body)
	if !current() {
		return nil, false
	}
	if status >= 400 && err == nil {
		respondErr(w, status, extractChzzkMessage(data, fallback))
		return nil, false
	}
	if err == nil && status == http.StatusOK {
		if content, ok := core.ManagementContent(data); ok {
			return content, true
		}
	}
	core.LogWarn("[Remote] %s 응답 확인 실패 (status=%d err=%t bytes=%d)", fallback, status, err != nil, len(data))
	respondErr(w, http.StatusBadGateway, fallback)
	return nil, false
}

func remoteAction(w http.ResponseWriter, r *http.Request, request core.PartyRequest, current func() bool, method, path string, body []byte, fallback string) bool {
	if !current() {
		return false
	}
	status, data, err := core.RequestManagementJSON(r.Context(), request, method, path, body)
	if !current() {
		return false
	}
	if status >= 400 && err == nil {
		respondErr(w, status, extractChzzkMessage(data, fallback))
		return false
	}
	if err == nil && core.ManagementActionOK(status, data) {
		return true
	}
	core.LogWarn("[Remote] %s 응답 확인 실패 (status=%d err=%t bytes=%d)", fallback, status, err != nil, len(data))
	respondErr(w, http.StatusBadGateway, fallback)
	return false
}

func handleChzzkRemoteFeedsGet(w http.ResponseWriter, r *http.Request) {
	size := 20
	if rawSize := strings.TrimSpace(r.URL.Query().Get("size")); rawSize != "" {
		if parsed, convErr := strconv.Atoi(rawSize); convErr == nil && parsed > 0 && parsed <= 100 {
			size = parsed
		}
	}
	typeFilters := strings.TrimSpace(r.URL.Query().Get("typeFilters"))
	if view := r.URL.Query().Get("watch"); remoteHistoryViewToken.MatchString(view) && len(typeFilters) <= 512 && size <= 20 {
		serveWatchedRemoteHistory(w, r, view, typeFilters, size)
		return
	}

	cid, request, current := activeChannelSession(w, r)
	if request == nil {
		return
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/news-feeds?size=%d", cid, size)
	if typeFilters != "" {
		path += "&typeFilters=" + url.QueryEscape(typeFilters)
	}

	data, ok := remoteCall(w, r, request, current, "GET", path, nil, "알림 피드 조회 실패")
	if !ok {
		return
	}

	var feeds []json.RawMessage
	var paged struct{ Data []json.RawMessage }
	if json.Unmarshal(data, &paged) == nil && paged.Data != nil {
		feeds = paged.Data
	} else if json.Unmarshal(data, &feeds) != nil || feeds == nil {
		respondErr(w, http.StatusBadGateway, "알림 피드 응답을 확인할 수 없습니다.")
		return
	}
	core.AddRemoteMissionActions(feeds)
	respondOK(w, map[string]any{"feeds": feeds})
}

func handleChzzkRemotePausePut(w http.ResponseWriter, r *http.Request) {
	cid, request, current := activeChannelSession(w, r)
	if request == nil {
		return
	}
	var req struct {
		Active bool `json:"active"`
	}
	if !bindJSON(w, r, &req) {
		return
	}

	body, _ := json.Marshal(core.DonationPauseFields{Active: &req.Active})
	path := core.ManagementPath(cid, core.ManageDonationPause)
	if !remoteAction(w, r, request, current, "PUT", path, body, "알림 정지/재개 변경 실패") {
		return
	}
	notifyRemoteChange(cid, "state")
	respondOK(w, map[string]any{"paused": req.Active,
		"canSendCommands": (core.DonationPauseFields{Active: &req.Active}).CommandBlockReason() == "",
	})
}

func handleChzzkRemoteVolumePatch(w http.ResponseWriter, r *http.Request) {
	cid, request, current := activeChannelSession(w, r)
	if request == nil {
		return
	}
	var req struct {
		Target string `json:"target"`
		Volume int    `json:"volume"`
	}
	if !bindJSON(w, r, &req) {
		return
	}

	vol := req.Volume
	if vol < 0 {
		vol = 0
	} else if vol > 100 {
		vol = 100
	}

	target := strings.ToUpper(strings.TrimSpace(req.Target))
	core.SetRemoteAction(w, target)
	var endpoint, field string
	switch target {
	case "TTS":
		endpoint, field = "chat-alert-setting", "ttsVolume"
	case "CHAT":
		endpoint, field = "chat-alert-setting", "alertVolume"
	case "VIDEO":
		endpoint, field = "video-alert-setting", "videoVolume"
	case "VIDEO_ALERT":
		endpoint, field = "video-alert-setting", "alertVolume"
	case "MISSION":
		endpoint, field = "mission-alert-setting", "alertVolume"
	default:
		respondErr(w, http.StatusBadRequest, "지원하지 않는 볼륨 대상입니다.")
		return
	}

	path := fmt.Sprintf("/manage/v1/channels/%s/donations/%s", cid, endpoint)
	checkPath, active := path, "alertActive"
	if target == "VIDEO" {
		checkPath, active = "/manage/v1/channels/"+cid+"/donations/video-setting", "donationActive"
	} else if target == "TTS" {
		active = "ttsActive"
	}
	settings, ok := remoteCall(w, r, request, current, http.MethodGet, checkPath, nil, "볼륨 설정 조회 실패")
	if !ok {
		return
	}
	var flags map[string]any
	if json.Unmarshal(settings, &flags) != nil || flags[active] != true {
		respondErr(w, http.StatusConflict, "해당 기능이 꺼져 있거나 상태를 확인할 수 없습니다.")
		return
	}
	// Studio patches just the selected slider; don't overwrite edits in another window.
	patchBody, _ := json.Marshal(map[string]int{field: vol})
	if !remoteAction(w, r, request, current, "PATCH", path, patchBody, "볼륨 설정 저장 실패") {
		return
	}
	notifyRemoteChange(cid, "state")
	respondOK(w, map[string]any{"target": target, "volume": vol})
}

func handleChzzkRemoteCommandPost(w http.ResponseWriter, r *http.Request) {
	cid, request, current := activeChannelSession(w, r)
	if request == nil {
		return
	}
	var req struct {
		Command    string `json:"command"`
		DonationID string `json:"donationId"`
		NewsFeedNo any    `json:"newsFeedNo"`
	}
	if !bindJSON(w, r, &req) {
		return
	}

	cmd := strings.ToUpper(strings.TrimSpace(req.Command))
	core.SetRemoteAction(w, cmd)
	var subPath string
	switch cmd {
	case "DONATION_TTS_REPLAY", "SUBSCRIPTION_TTS_REPLAY":
		subPath = "/tts/replay-command"
	case "SKIP", "PLAY", "STOP", "IGNORE":
		subPath = core.ManageDonationCommand
	default:
		respondErr(w, http.StatusBadRequest, "지원하지 않는 리모컨 명령입니다.")
		return
	}

	if cmd != "SKIP" && strings.TrimSpace(req.DonationID) == "" && req.NewsFeedNo == nil {
		respondErr(w, http.StatusBadRequest, "대상 알림을 확인해 주세요.")
		return
	}
	state, ok := remoteCall(w, r, request, current, http.MethodGet, core.ManagementPath(cid, core.ManageDonationPause), nil, "알림 상태 조회 실패")
	if !ok {
		return
	}
	var pause core.DonationPauseFields
	if json.Unmarshal(state, &pause) != nil || pause.CommandBlockReason() != "" {
		respondErr(w, http.StatusConflict, "알림이 정지 중이거나 상태를 확인할 수 없습니다.")
		return
	}
	body, _ := json.Marshal(core.DonationCommandFields{Command: cmd, DonationID: strings.TrimSpace(req.DonationID), NewsFeedNo: req.NewsFeedNo})
	path := core.ManagementPath(cid, subPath)
	if !remoteAction(w, r, request, current, "POST", path, body, "리모컨 명령 전송 실패") {
		return
	}
	notifyRemoteChange(cid, "refresh")
	respondOK(w, map[string]any{"status": "ok", "command": cmd})
}

func handleChzzkAdTimelineGet(w http.ResponseWriter, r *http.Request) {
	cid, _, current := activeChannelSession(w, r)
	if current == nil {
		return
	}
	st, _, err := fetchAdTimelineForDisplay(r.Context(), cid)
	if !current() {
		return
	}
	if err != nil {
		respondErr(w, http.StatusBadGateway, "광고 일정을 확인할 수 없습니다.")
		return
	}
	respondOK(w, core.AdTimelineDisplay(st))
}

func handleChzzkRemoteAdPostponePost(w http.ResponseWriter, r *http.Request) {
	cid, request, current := activeChannelSession(w, r)
	if request == nil {
		return
	}
	if !adPostponeMu.TryLock() {
		respondErr(w, http.StatusConflict, "다른 광고 미루기 요청을 처리 중입니다.")
		return
	}
	defer adPostponeMu.Unlock()
	before, _, err := fetchAdTimelineState(r.Context(), cid)
	if !current() {
		return
	}
	if err != nil {
		respondErr(w, http.StatusBadGateway, "현재 광고 상태를 확인할 수 없습니다.")
		return
	}
	if !before.CanPostpone() {
		respondErr(w, http.StatusConflict, "현재 상태에서는 중간 광고를 미룰 수 없습니다.")
		return
	}
	path := fmt.Sprintf("/manage/v2/channels/%s/live-ad-schedule/postpone", cid)
	if !remoteAction(w, r, request, current, "POST", path, nil, "중간 광고 미루기 실패") {
		return
	}
	after, _, err := fetchAdTimelineState(r.Context(), cid)
	if !current() {
		return
	}
	if err == nil {
		globalAdMonitor.NotifyExternalPostpone(after)
	}
	notifyRemoteChange(cid, "refresh")
	respondOK(w, map[string]any{"status": "ok", "timeline": core.AdTimelineDisplay(after)})
}

var remoteMissionMu sync.Mutex

func handleChzzkRemoteMissionPut(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cid, ok := requireDonationChannel(w, r)
		if !ok {
			return
		}
		request, current := partySession(cid)
		if !current() {
			respondChannelSessionChanged(w)
			return
		}
		if r.Header.Get("X-ChzzkDock-Channel") == "" {
			respondErr(w, http.StatusConflict, "채널을 확인할 수 없습니다. 독을 새로고침해 주세요.")
			return
		}
		var req struct {
			ID json.RawMessage `json:"missionDonationId"`
		}
		if id := strings.TrimSpace(r.URL.Query().Get("missionDonationId")); id != "" {
			req.ID, _ = json.Marshal(id)
		} else if !bindJSON(w, r, &req) {
			return
		}
		if !remoteMissionMu.TryLock() {
			respondErr(w, http.StatusConflict, "다른 미션을 처리 중입니다. 잠시 후 다시 확인해 주세요.")
			return
		}
		defer remoteMissionMu.Unlock()
		result, status, message := core.ActOnMission(r.Context(), cid, action, req.ID, request, current)
		if status != http.StatusOK {
			respondErr(w, status, message)
			return
		}
		notifyRemoteChange(cid, "refresh")
		respondOK(w, struct {
			core.RemoteMission
			Actions core.RemoteMissionActionWindow `json:"dockMissionActions"`
		}{RemoteMission: result, Actions: result.ActionWindow()})
	}
}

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

func handleChzzkRemotePartyGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}

	path := fmt.Sprintf("/manage/v1/channels/%s/party", cid)
	_, data, ok := callChzzkCheckedCtx(r.Context(), w, "GET", path, nil, "파티 상태 조회 실패")
	if !ok {
		return
	}

	var raw core.PartyState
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
			"members":       []core.PartyMember{},
			"myChannelId":   cid,
		})
		return
	}

	info := raw.Content.Info
	isHost := info.IsHost || (info.Host != nil && info.Host.ChannelID == cid)
	members := raw.Members(cid)
	if r.URL.Query().Get("includeLive") == "1" && info.PartyNo > 0 && resolveActiveChannelId() == cid {
		core.ApplyPartyMemberLive(members, channelIdRegex.MatchString, func(ctx context.Context, channel string) (string, error) {
			status, err := fetchLiveStatusForDisplay(ctx, channel)
			if err != nil || status == nil {
				return "", err
			}
			return status.Status, nil
		}, func(key string, live bool) {
			update, _ := json.Marshal(map[string]any{"key": key, "live": live})
			broadcastDockEvent("party-member-live", string(update))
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
		if tStatus, tData, tErr := callChzzkCtx(r.Context(), "GET", tokPath, nil, true); tErr == nil && tStatus == http.StatusOK {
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
func partySession(cid string) (core.PartyRequest, func() bool) {
	_, revision := dockAccountSnapshot()
	cfg := core.LoadConfig()
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	current := func() bool {
		active := core.LoadConfig()
		activeID, activeRevision := dockAccountSnapshot()
		return activeID == cid && activeRevision == revision && cfg.NidAut != "" && cfg.NidSes != "" &&
			active.NidAut == cfg.NidAut && active.NidSes == cfg.NidSes
	}
	request := func(ctx context.Context, method, path string, body io.Reader, contentType string) (int, []byte, error) {
		return doChzzkRequestWithConfig(ctx, &client, method, chzzkApiBaseURL+path, body, contentType, &cfg)
	}
	return request, current
}

type partyCall func(context.Context, string, string) (int, []byte, error)

func readParty(ctx context.Context, call partyCall, path string) *core.PartyState {
	status, data, err := call(ctx, http.MethodGet, path)
	var party core.PartyState
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &party) != nil {
		return nil
	}
	return &party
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

func handleChzzkRemotePartyStartPut(w http.ResponseWriter, r *http.Request) {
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
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	if req.ChannelID != cid {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	runPartyMutation(w, r, cid, func(ctx context.Context, call partyCall, current func() bool) (int, string) {
		status, message := startWaitingParty(ctx, cid, req.PartyNo, call, current)
		if status == http.StatusOK {
			core.LogInfo("[Party] 파티 시작 완료 (channel=%s, partyNo=%d)", cid, req.PartyNo)
		} else {
			core.LogWarn("[Party] 파티 시작 거부/실패 (channel=%s, partyNo=%d, status=%d, msg=%s)", cid, req.PartyNo, status, message)
		}
		return status, message
	})
}

func runPartyMutation(w http.ResponseWriter, r *http.Request, cid string, mutate func(context.Context, partyCall, func() bool) (int, string)) {
	release, ok := core.BeginPartyMutation(cid)
	if !ok {
		respondErr(w, http.StatusConflict, "다른 파티 요청을 이미 처리하고 있습니다.")
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	request, current := partySession(cid)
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

func handleChzzkPartyDonationEligibleGet(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	channel := query.Get("channelId")
	partyNo, err := strconv.ParseInt(query.Get("partyNo"), 10, 64)
	if err != nil || partyNo <= 0 || !channelIdRegex.MatchString(channel) {
		respondErr(w, http.StatusBadRequest, "파티를 확인할 수 없습니다.")
		return
	}
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	if channel != cid {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	request, current := partySession(cid)
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	if !current() {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	base := fmt.Sprintf("/manage/v1/channels/%s", cid)
	status, body, err := request(ctx, http.MethodGet, base+"/party", nil, "")
	var party core.PartyState
	if err != nil || status != http.StatusOK || json.Unmarshal(body, &party) != nil {
		respondErr(w, http.StatusBadGateway, "파티 정보를 불러오지 못했습니다.")
		return
	}
	if !current() || !party.ActiveHost(cid, partyNo) {
		respondErr(w, http.StatusConflict, "같은 파티의 방장인지 확인할 수 없습니다.")
		return
	}

	path := fmt.Sprintf("%s/parties/%d/donation/available-members", base, partyNo)
	status, body, err = request(ctx, http.MethodGet, path, nil, "")
	var eligibility struct {
		Content core.PartyEligibility `json:"content"`
	}
	if !current() {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(body, &eligibility) != nil || eligibility.Content.Members == nil {
		respondErr(w, http.StatusBadGateway, "후원 참여 가능 목록을 불러오지 못했습니다.")
		return
	}
	members, ok := party.EligibleMembers(eligibility.Content, channelIdRegex.MatchString)
	if !ok {
		respondErr(w, http.StatusConflict, "파티 참여자가 변경됐습니다. 다시 확인해 주세요.")
		return
	}
	respondOK(w, map[string]any{"channelId": cid, "partyNo": partyNo, "members": members})
}

func handleChzzkRemotePartyExcludePost(w http.ResponseWriter, r *http.Request) {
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
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	if cid != req.ChannelID {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	runPartyMutation(w, r, cid, func(ctx context.Context, call partyCall, current func() bool) (int, string) {
		path := fmt.Sprintf("/manage/v1/channels/%s/party", cid)
		owned := func(party *core.PartyState) bool {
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

func handleChzzkRemotePartyCreatePost(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	name, ok := readPartyName(w, r, "파티명을 입력해 주세요.")
	if !ok {
		return
	}

	path := fmt.Sprintf("/manage/v1/channels/%s/party?partyName=%s", cid, url.QueryEscape(name))
	if _, _, ok := callChzzkCheckedCtx(r.Context(), w, "POST", path, []byte("{}"), "파티 생성 실패"); !ok {
		return
	}
	respondOK(w, map[string]any{"status": "ok", "partyName": name})
}

func handleChzzkRemotePartyNamePut(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	name, ok := readPartyName(w, r, "변경할 파티명을 입력해 주세요.")
	if !ok {
		return
	}

	path := fmt.Sprintf("/manage/v1/channels/%s/party/name?partyName=%s", cid, url.QueryEscape(name))
	if _, _, ok := callChzzkCheckedCtx(r.Context(), w, "PUT", path, []byte("{}"), "파티명 변경 실패"); !ok {
		return
	}
	respondOK(w, map[string]any{"status": "ok", "partyName": name})
}

func handleChzzkRemotePartyTokenPatch(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	partyNo, convErr := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("partyNo")), 10, 64)
	if convErr != nil || partyNo <= 0 {
		respondErr(w, http.StatusBadRequest, "유효한 파티 번호가 필요합니다.")
		return
	}

	path := fmt.Sprintf("/manage/v1/channels/%s/parties/%d/invitation/token", cid, partyNo)
	_, data, ok := callChzzkCheckedCtx(r.Context(), w, http.MethodPatch, path, []byte("{}"), "초대 링크 처리 실패")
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

func handleChzzkRemotePartyJoinPost(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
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
	if sStatus, sData, sErr := callChzzkCtx(r.Context(), "GET", sumPath, nil, true); sErr == nil && sStatus == http.StatusOK {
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
	if _, _, ok := callChzzkCheckedCtx(r.Context(), w, "POST", acceptPath, []byte("{}"), "파티 합류 실패"); !ok {
		return
	}
	respondOK(w, map[string]any{"status": "ok", "partyName": partyTitle})
}

func handleChzzkRemotePartyLeavePost(w http.ResponseWriter, r *http.Request) {
	cid, ok := requireChannelID(w, r)
	if !ok {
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
	if _, _, ok := callChzzkCheckedCtx(r.Context(), w, "POST", path, []byte("{}"), "파티 퇴장 실패"); !ok {
		return
	}
	respondOK(w, map[string]any{"status": "ok"})
}

func handleChzzkRemotePartyEndPost(w http.ResponseWriter, r *http.Request) {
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
	cid, ok := requireChannelID(w, r)
	if !ok {
		return
	}
	if cid != req.ChannelID {
		respondErr(w, http.StatusConflict, "선택한 계정이 바뀌었습니다.")
		return
	}
	release, ok := core.BeginPartyMutation(cid)
	if !ok {
		respondErr(w, http.StatusConflict, "다른 파티 요청을 처리 중입니다.")
		return
	}
	defer release()

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	request, current := partySession(cid)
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

	donation := core.NewPartyDonationScope(ctx, cid, req.PartyNo, current, channelIdRegex.MatchString, request)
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

func handleChzzkOpenChannelPost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChannelID string `json:"channelId"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	cid := strings.TrimSpace(req.ChannelID)
	if !channelIdRegex.MatchString(cid) {
		respondErr(w, http.StatusBadRequest, "유효한 채널 ID가 아닙니다.")
		return
	}
	openBrowserFn("https://chzzk.naver.com/live/" + cid)
	respondOK(w, map[string]any{"status": "ok"})
}

func formatChzzkDate(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 10 && s[4] == '-' && s[7] == '-' {
		return strings.ReplaceAll(s[:10], "-", ".") + "."
	}
	return s
}

func normalizeChzzkGrade(rawGrade, historyGradeName string) string {
	g := strings.ToUpper(strings.TrimSpace(rawGrade))
	switch g {
	case "ROOKIE", "GRADE_3":
		return "ROOKIE"
	case "PRO", "GRADE_2":
		return "PRO"
	case "CHALLENGER", "GRADE_1_5":
		return "CHALLENGER"
	case "PARTNER", "GRADE_1":
		return "PARTNER"
	}
	switch strings.TrimSpace(historyGradeName) {
	case "루키":
		return "ROOKIE"
	case "프로":
		return "PRO"
	case "챌린저":
		return "CHALLENGER"
	case "파트너":
		return "PARTNER"
	}
	return g
}

// nil은 조회 실패다. 정상인 0·false·빈 이력과 구분한다.
func fetchMyPagePart[T any](ctx context.Context, request core.PartyRequest, path string) *T {
	status, data, err := request(ctx, http.MethodGet, path, nil, "")
	var result struct {
		Content *T `json:"content"`
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &result) != nil {
		return nil
	}
	return result.Content
}

func handleChzzkMyPageGet(w http.ResponseWriter, r *http.Request) {
	cid, request, current := activeChannelSession(w, r)
	if request == nil {
		return
	}

	type profileSummaryContent struct {
		FollowerCount            *int `json:"followerCount"`
		SubscriberCount          *int `json:"subscriberCount"`
		TotalLiveDurationSeconds *int `json:"totalLiveDurationSeconds"`
	}
	type proQualContent struct {
		NumberOfFollowers                *int   `json:"numberOfFollowers"`
		NumberOfViewers                  *int   `json:"numberOfViewers"`
		MinutesOfLiveStreamingTime       *int   `json:"minutesOfLiveStreamingTime"`
		IsTwoFactorAuthenticationEnabled *bool  `json:"isTwoFactorAuthenticationEnabled"`
		IsQualified                      *bool  `json:"isQualified"`
		StreamerCurrentGrade             string `json:"streamerCurrentGrade"`
		IsCpAvailable                    *bool  `json:"isCpAvailable"`
	}
	type gradeHistoryItem struct {
		Grade                      string  `json:"grade"`
		GradeName                  string  `json:"gradeName"`
		IsAvailableToEarnProfit    *bool   `json:"isAvailableToEarnProfit"`
		DonationCommissionRate     float64 `json:"donationCommissionRate"`
		SubscriptionCommissionRate float64 `json:"subscriptionCommissionRate"`
		AdCommissionRate           float64 `json:"adCommissionRate"`
		CreatedDate                string  `json:"createdDate"`
	}

	type monetizationInfo struct {
		StreamerCurrentGrade string `json:"streamerCurrentGrade"`
		TwoFactor            *bool  `json:"isTwoFactorAuthenticationEnabled"`
		CpAvailable          *bool  `json:"cpAvailable"`
		StreamerAgreement    struct {
			AgreedDate string `json:"agreedDate"`
		} `json:"streamerAgreement"`
	}
	var (
		summary  *profileSummaryContent
		proQual  *proQualContent
		initInfo *monetizationInfo
		history  []gradeHistoryItem
		wg       sync.WaitGroup
	)

	type gradeHistory struct {
		List []gradeHistoryItem `json:"streamerCenterGradeHistoryResponseList"`
	}
	base := "/manage/v1/channels/" + cid
	wg.Add(4)
	go func() {
		defer wg.Done()
		summary = fetchMyPagePart[profileSummaryContent](r.Context(), request, base+"/profile-summary")
	}()
	go func() {
		defer wg.Done()
		initInfo = fetchMyPagePart[monetizationInfo](r.Context(), request, base+"/monetization/init")
	}()
	go func() {
		defer wg.Done()
		proQual = fetchMyPagePart[proQualContent](r.Context(), request, base+"/pro-contract/qualification/metrics")
	}()
	go func() {
		defer wg.Done()
		if result := fetchMyPagePart[gradeHistory](r.Context(), request, base+"/streamer/grade/history"); result != nil {
			history = result.List
		}
	}()
	wg.Wait()
	if !current() {
		return
	}
	if summary == nil && initInfo == nil && proQual == nil && history == nil {
		respondErr(w, http.StatusBadGateway, "마이페이지 정보를 불러오지 못했습니다.")
		return
	}

	var rawGrade, agreedAt string
	if initInfo != nil {
		rawGrade = strings.TrimSpace(initInfo.StreamerCurrentGrade)
		agreedAt = formatChzzkDate(initInfo.StreamerAgreement.AgreedDate)
		if proQual != nil {
			if proQual.IsTwoFactorAuthenticationEnabled == nil || (initInfo.TwoFactor != nil && *initInfo.TwoFactor) {
				proQual.IsTwoFactorAuthenticationEnabled = initInfo.TwoFactor
			}
			if proQual.IsCpAvailable == nil || (initInfo.CpAvailable != nil && *initInfo.CpAvailable) {
				proQual.IsCpAvailable = initInfo.CpAvailable
			}
		}
	}
	if rawGrade == "" && proQual != nil {
		rawGrade = strings.ToUpper(strings.TrimSpace(proQual.StreamerCurrentGrade))
	}
	historyGradeName := ""
	if len(history) > 0 {
		if rawGrade == "" {
			rawGrade = strings.ToUpper(strings.TrimSpace(history[0].Grade))
		}
		historyGradeName = history[0].GradeName
	}
	grade := normalizeChzzkGrade(rawGrade, historyGradeName)
	partial := summary == nil || summary.FollowerCount == nil || summary.SubscriberCount == nil ||
		summary.TotalLiveDurationSeconds == nil || initInfo == nil || grade == "" || history == nil ||
		(grade == "ROOKIE" && proQual == nil)

	respondOK(w, map[string]any{
		"code":             200,
		"channelId":        cid,
		"grade":            grade,
		"joinedDate":       agreedAt,
		"summary":          summary,
		"proQualification": proQual,
		"history":          history,
		"partial":          partial,
		"studioMyPageUrl":  fmt.Sprintf("https://studio.chzzk.naver.com/%s/my", cid),
	})
}
