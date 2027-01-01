package app

import (
	"bytes"
	"chzzk-dock/internal/core"
	"chzzk-dock/internal/party"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// 치지직의 여러 응답을 독 화면에 필요한 값만 담은 JSON으로 합친다.
type CleanChatMode struct {
	EmojiOnly bool `json:"emojiOnly"`
	SlowSec   int  `json:"slowSec"`
}

type CleanDonations struct {
	Chat                    bool `json:"chat"`
	Video                   bool `json:"video"`
	Mission                 bool `json:"mission"`
	Subscription            bool `json:"subscription"`
	SubscriptionUnavailable bool `json:"subscriptionUnavailable,omitempty"`
	SubscriptionUnsupported bool `json:"subscriptionUnsupported,omitempty"`
}

type CleanChannelProfile struct {
	ChannelID             string `json:"channelId"`
	Nickname              string `json:"nickname"`
	ProfileImageURL       string `json:"profileImageUrl"`
	FollowerCount         int    `json:"followerCount"`
	IsLive                bool   `json:"isLive"`
	SubscriptionAvailable *bool  `json:"subscriptionAvailable,omitempty"`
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
func (s *Server) requireChannelID(w http.ResponseWriter, _ *http.Request) (string, bool) {
	if id := s.resolveActiveChannelId(); id != "" {
		return id, true
	}
	respondErr(w, http.StatusUnauthorized, "로그인이 필요하거나 채널 식별자를 확인할 수 없습니다.")
	return "", false
}

// mergeChzzkSettingMap: 치지직 실시간 설정을 GET한 뒤 기존 Content 위에 변경 필드만 병합해 PUT/PATCH 전송합니다.
func (s *Server) mergeChzzkSettingMap(ctx context.Context, method, path string, updates map[string]any) (int, []byte, error) {
	getStatus, getData, getErr := s.callChzzkCtx(ctx, http.MethodGet, path, nil, true)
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
	return s.callChzzkCtx(ctx, method, path, payload, true)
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

func (s *Server) doChzzkRequestCtx(ctx context.Context, method, targetURL string, bodyReader io.Reader, contentType string, withAuth bool) (int, []byte, error) {
	var auth *core.Config
	if withAuth {
		cfg := core.LoadConfig()
		auth = &cfg
	}
	return doChzzkRequestWithConfig(ctx, s.httpClient, method, targetURL, bodyReader, contentType, auth)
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
func (s *Server) callChzzk(method, path string, bodyBytes []byte, withAuth bool) (int, []byte, error) {
	return s.callChzzkCtx(context.Background(), method, path, bodyBytes, withAuth)
}

func (s *Server) callChzzkCtx(ctx context.Context, method, path string, bodyBytes []byte, withAuth bool) (int, []byte, error) {
	var bodyReader io.Reader
	contentType := ""
	if len(bodyBytes) > 0 {
		bodyReader = bytes.NewReader(bodyBytes)
		if withAuth {
			contentType = "application/json"
		}
	}
	return s.doChzzkRequestCtx(ctx, method, s.chzzkAPIBaseURL+path, bodyReader, contentType, withAuth)
}

// 채팅 모드

func handleChzzkGet[T any](w http.ResponseWriter, r *http.Request, requireChannel func(http.ResponseWriter, *http.Request) (string, bool), fetch func(string) (T, error)) {
	cid, ok := requireChannel(w, r)
	if !ok {
		return
	}
	res, err := fetch(cid)
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, res)
}

func (s *Server) activeChannelSession(w http.ResponseWriter, r *http.Request) (string, party.PartyRequest, func() bool) {
	cid, request, current := s.captureActiveChannelSession(w, r)
	if request == nil {
		return "", nil, nil
	}
	return cid, request, func() bool { return requireCurrentChannelSession(w, current) }
}

// Require the channel displayed when the user opened a sensitive action.
func (s *Server) captureDisplayedChannel(w http.ResponseWriter, r *http.Request) (string, party.PartyRequest, func() bool) {
	if r.Header.Get("X-ChzzkDock-Channel") == "" || s.dockLoginPending() {
		respondChannelSessionChanged(w)
		return "", nil, nil
	}
	return s.captureActiveChannelSession(w, r)
}

// captureActiveChannelSession returns a side-effect-free guard, safe to use for queued events.
func (s *Server) captureActiveChannelSession(w http.ResponseWriter, r *http.Request) (string, party.PartyRequest, func() bool) {
	cid, ok := s.requireDonationChannel(w, r)
	if !ok {
		return "", nil, nil
	}
	request, current := s.partySession(cid)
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
var (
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

func (s *Server) callChzzkCheckedCtx(ctx context.Context, w http.ResponseWriter, method, path string, bodyBytes []byte, fallbackErr string) ([]byte, bool) {
	status, data, err := s.callChzzkCtx(ctx, method, path, bodyBytes, true)
	if err != nil {
		respondErr(w, http.StatusBadGateway, fallbackErr)
		return data, false
	}
	if status >= 400 {
		respondErr(w, status, extractChzzkMessage(data, fallbackErr))
		return data, false
	}
	return data, true
}
