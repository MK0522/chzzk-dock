package app

import (
	"chzzk-dock/internal/core"
	"chzzk-dock/internal/party"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
)

type CleanStreamingUrls struct {
	ChatUrl        string `json:"chatUrl,omitempty"`
	DonationUrl    string `json:"donationUrl,omitempty"`
	VideoUrl       string `json:"videoUrl,omitempty"`
	MissionUrl     string `json:"missionUrl,omitempty"`
	PartyAmountUrl string `json:"partyAmountUrl,omitempty"`
	PartyTickerUrl string `json:"partyTickerUrl,omitempty"`
	GiftUrl        string `json:"giftUrl,omitempty"`
	FeverTimeUrl   string `json:"feverTimeUrl,omitempty"`
	ShopUrl        string `json:"shopUrl,omitempty"`
}

// CleanStreamingInfo: 스트림 키 + 8대 위젯 URL 통합
type CleanStreamingInfo struct {
	StreamKey          string `json:"streamKey"`
	StreamUrl          string `json:"streamUrl,omitempty"`
	CleanStreamingUrls        // 임베딩
}

func decodeStreamingInfo(data []byte) (*CleanStreamingInfo, error) {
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
			FevertimeSessionIOChannelId     string `json:"fevertimeSessionIOChannelId"`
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
	if c.FevertimeSessionIOChannelId != "" {
		info.FeverTimeUrl = "https://chzzk.naver.com/fever-time/" + c.FevertimeSessionIOChannelId
	}
	if c.StreamerShopSessionIOChannelId != "" {
		info.ShopUrl = "https://chzzk.naver.com/product-purchase/" + c.StreamerShopSessionIOChannelId
	}

	return info, nil
}

func (s *Server) handleChzzkStreamingUrlsGet(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.captureDisplayedChannel(w, r)
	if request == nil {
		return
	}
	status, data, err := request(r.Context(), http.MethodGet, fmt.Sprintf("/manage/v1/channels/%s/streaming-info", cid), nil, "")
	if !requireCurrentChannelSession(w, current) {
		return
	}
	info, parseErr := decodeStreamingInfo(data)
	if err != nil || status != http.StatusOK || parseErr != nil {
		respondErr(w, http.StatusBadGateway, "스트리밍 정보 조회 실패")
		return
	}
	respondOK(w, info)
}

func (s *Server) handleChzzkStreamKeyPut(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.captureDisplayedChannel(w, r)
	if request == nil {
		return
	}
	status, data, err := request(r.Context(), http.MethodPut, fmt.Sprintf("/manage/v1/channels/%s/streams/change-key", cid), nil, "")
	if !requireCurrentChannelSession(w, current) {
		return
	}
	var raw struct {
		Content struct {
			StreamKey string `json:"streamKey"`
		} `json:"content"`
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &raw) != nil || raw.Content.StreamKey == "" {
		respondErr(w, http.StatusBadGateway, "스트림 키 재발급 실패")
		return
	}
	respondOK(w, map[string]string{"streamKey": raw.Content.StreamKey})
}

func (s *Server) fetchChannelProfileFromChzzk(channelId string) (*CleanChannelProfile, error) {
	path := fmt.Sprintf("/service/v1/channels/%s", channelId)
	status, data, err := s.callChzzk("GET", path, nil, false)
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
			SubscriptionAvailability *bool  `json:"subscriptionAvailability"`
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

func (s *Server) handleChzzkProfileGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	_, revision := s.dockAccountSnapshot()
	profile, err := s.fetchChannelProfileFromChzzk(cid)
	if err != nil {
		respondErr(w, 502, "채널 정보를 확인하지 못했어요.")
		return
	}
	if !s.rememberSubscriptionCapability(cid, revision, profile.SubscriptionAvailable, "") {
		respondChannelSessionChanged(w)
		return
	}
	respondOK(w, profile)
}

func (s *Server) fetchLiveStatusForDisplay(ctx context.Context, channel string) (*CleanLiveStatus, error) {
	account, generation := s.dockAccountSnapshot()
	return s.displayLiveStatusReads.Fetch(ctx, core.LiveStatusReadKey{
		Channel:    channel,
		Account:    account,
		Generation: generation,
	}, s.fetchLiveStatusWithCtx)
}

func (s *Server) handleChzzkLiveStatusGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	liveStatus, err := s.fetchLiveStatusForDisplay(r.Context(), cid)
	if err != nil {
		core.LogWarn("[BFF] 치지직 라이브 상태 조회 실패: %v", err)
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	respondOK(w, liveStatus)
}

func (s *Server) handleChzzkUserStatusGet(w http.ResponseWriter, r *http.Request) {
	_, revision := s.dockAccountSnapshot()
	cfg := core.LoadConfig()
	if cfg.NidAut == "" {
		respondOK(w, map[string]any{
			"loggedIn": false,
		})
		return
	}
	var cid, cname, avatar string
	var ok bool
	if cfg.NidSes != "" {
		cid, cname, avatar, ok = s.fetchSessionUserStatus(cfg.NidAut, cfg.NidSes)
	}
	if !ok {
		if s.tryRefreshActiveSession(r.Context(), "user-status", cfg.NidSes, false) {
			_, revision = s.dockAccountSnapshot()
			cfg = core.LoadConfig()
			cid, cname, avatar, ok = s.fetchSessionUserStatus(cfg.NidAut, cfg.NidSes)
		}
	}
	if !ok {
		respondOK(w, map[string]any{
			"loggedIn": false,
		})
		return
	}
	if !s.cacheVerifiedChannel(cfg, revision, cid) {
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
func (s *Server) handleChzzkSessionBootstrap(w http.ResponseWriter, r *http.Request) {
	_, revision := s.dockAccountSnapshot()
	core.InvalidateConfigCache()
	cfg := core.LoadConfig()
	configMap := buildMaskedConfigResponse(cfg)

	views := s.buildSessionViews(cfg)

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
	} else if cfg.NidAut != "" {
		if len(views) == 0 && cfg.NidSes != "" {
			cid, cname, avatar, ok := s.fetchSessionUserStatus(cfg.NidAut, cfg.NidSes)
			if ok {
				loggedIn = true
				channelID = cid
				channelName = cname
				profileImageURL = avatar
			}
		}
		if !loggedIn {
			if s.tryRefreshActiveSession(r.Context(), "bootstrap", cfg.NidSes, false) {
				_, revision = s.dockAccountSnapshot()
				cfg = core.LoadConfig()
				configMap = buildMaskedConfigResponse(cfg)
				views = s.buildSessionViews(cfg)
				if len(views) > 0 && !views[0].Expired && views[0].ChannelID != "" {
					loggedIn = true
					channelID = views[0].ChannelID
					channelName = views[0].ChannelName
					profileImageURL = views[0].ProfileImageURL
					subscriptionAvailable = views[0].SubscriptionAvailable
				}
			}
		}
	}

	if loggedIn && channelID != "" && !s.cacheVerifiedChannel(cfg, revision, channelID) {
		respondErr(w, http.StatusConflict, "계정이 변경되었습니다.")
		return
	}

	_, verifiedRevision := s.dockAccountSnapshot()
	if loggedIn && (channelName == "" || profileImageURL == "") && channelID != "" {
		if prof, err := s.fetchChannelProfileFromChzzk(channelID); err == nil && prof != nil {
			if channelName == "" {
				channelName = prof.Nickname
			}
			if profileImageURL == "" {
				profileImageURL = prof.ProfileImageURL
			}
			if subscriptionAvailable == nil {
				subscriptionAvailable = prof.SubscriptionAvailable

			}
		}
	}

	if !s.tagDockSessionList(views, cfg) {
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
	if loggedIn && !s.rememberSubscriptionCapability(channelID, verifiedRevision, subscriptionAvailable, "") {
		respondChannelSessionChanged(w)
		return
	}
	if subscriptionAvailable != nil {
		resp["subscriptionAvailable"] = *subscriptionAvailable
	}
	respondOK(w, resp)
}

func (s *Server) handleChzzkOpenChannelPost(w http.ResponseWriter, r *http.Request) {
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
	s.openBrowserFn("https://chzzk.naver.com/live/" + cid)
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
func fetchMyPagePart[T any](ctx context.Context, request party.PartyRequest, path string) *T {
	status, data, err := request(ctx, http.MethodGet, path, nil, "")
	var result struct {
		Content *T `json:"content"`
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &result) != nil {
		return nil
	}
	return result.Content
}

func (s *Server) handleChzzkMyPageGet(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.activeChannelSession(w, r)
	if request == nil {
		return
	}

	_, gradeGeneration := s.dockAccountSnapshot()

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
	if (initInfo != nil && strings.TrimSpace(initInfo.StreamerCurrentGrade) != "" || proQual != nil && strings.TrimSpace(proQual.StreamerCurrentGrade) != "") && current() {
		s.rememberSubscriptionCapability(cid, gradeGeneration, nil, grade)
	}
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
