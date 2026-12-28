package app

import (
	"chzzk-dock/internal/party"
	"bytes"
	"chzzk-dock/internal/core"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Calls must hold broadcastSettingsMu. Retain the existing opaque epoch:sequence wire format.
func (s *Server) advanceBroadcastSettingsRevision() {
	s.broadcastSettingsSequence++
	s.broadcastSettingsRevision = fmt.Sprintf("%s:%d", s.broadcastSettingsEpoch, s.broadcastSettingsSequence)
}

type broadcastChannelSession struct {
	channel    string
	generation uint64
	request    party.PartyRequest
	current    func() bool
}

func (s *Server) captureBroadcastChannelSession(w http.ResponseWriter, r *http.Request) (broadcastChannelSession, bool) {
	s.dockAccountMu.RLock()
	defer s.dockAccountMu.RUnlock()
	if !requireCurrentChannelSession(w, func() bool { return !s.dockLoginPending() }) {
		return broadcastChannelSession{}, false
	}
	cid, request, current := s.captureActiveChannelSession(w, r)
	if request == nil {
		return broadcastChannelSession{}, false
	}
	_, generation := s.dockAccountSnapshot()
	return broadcastChannelSession{
		channel: cid, generation: generation, request: request,
		current: func() bool { return !s.dockLoginPending() && current() },
	}, true
}

func (bs broadcastChannelSession) prepare(s *Server, w http.ResponseWriter) bool {
	if !requireCurrentChannelSession(w, bs.current) {
		return false
	}
	// An A → B → A switch also invalidates a pre-switch draft revision.
	if s.broadcastSettingsAccountGeneration != bs.generation {
		s.broadcastSettingsAccountGeneration = bs.generation
		s.advanceBroadcastSettingsRevision()
	}
	return true
}

func (bs broadcastChannelSession) call(w http.ResponseWriter, ctx context.Context, method string, payload []byte) (int, []byte, error, bool) {
	if !requireCurrentChannelSession(w, bs.current) {
		return 0, nil, nil, false
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/live-setting/normal", bs.channel)
	var body io.Reader
	contentType := ""
	if len(payload) > 0 {
		body, contentType = bytes.NewReader(payload), "application/json"
	}
	status, data, err := bs.request(ctx, method, path, body, contentType)
	return status, data, err, requireCurrentChannelSession(w, bs.current)
}

func (s *Server) handleChzzkBroadcastGet(w http.ResponseWriter, r *http.Request) {
	session, ok := s.captureBroadcastChannelSession(w, r)
	if !ok {
		return
	}
	s.serveChzzkBroadcastGet(w, r, session)
}

func (s *Server) serveChzzkBroadcastGet(w http.ResponseWriter, r *http.Request, session broadcastChannelSession) {
	s.broadcastSettingsMu.Lock()
	defer s.broadcastSettingsMu.Unlock()
	if !session.prepare(s, w) {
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
	w.Header().Set("X-ChzzkDock-Revision", s.broadcastSettingsRevision)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw.Content)
}

func (s *Server) broadcastLiveSettingsEvent(sentBody, respData []byte, requestID, revision, channelID string) {
	s.broadcastLiveSettingsEventForSession(sentBody, respData, requestID, revision, channelID, nil)
}

func (s *Server) broadcastLiveSettingsEventForSession(sentBody, respData []byte, requestID, revision, channelID string, current func() bool) {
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
		s.sendDockEvent(dockEvent{name: "broadcast-updated", data: string(b), current: current})
	}
}

func (s *Server) handleChzzkBroadcastPut(w http.ResponseWriter, r *http.Request) {
	session, ok := s.captureBroadcastChannelSession(w, r)
	if !ok {
		return
	}
	s.serveChzzkBroadcastPut(w, r, session)
}

func (s *Server) serveChzzkBroadcastPut(w http.ResponseWriter, r *http.Request, session broadcastChannelSession) {
	s.broadcastSettingsMu.Lock()
	defer s.broadcastSettingsMu.Unlock()
	if !session.prepare(s, w) {
		return
	}
	if revision := r.Header.Get("X-ChzzkDock-Revision"); revision != "" && revision != s.broadcastSettingsRevision {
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
					s.finishBroadcastSettingsPut(w, r, session, retryBody, retryData, "drops_disabled")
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
	s.finishBroadcastSettingsPut(w, r, session, body, data, "")
}

func (s *Server) finishBroadcastSettingsPut(w http.ResponseWriter, r *http.Request, session broadcastChannelSession, body, data []byte, fallback string) {
	// Don't hold the account lock across network requests. Only the local commit
	// and queueing must be atomic with respect to account switches.
	s.dockAccountMu.RLock()
	if !session.current() {
		s.dockAccountMu.RUnlock()
		respondChannelSessionChanged(w)
		return
	}
	s.advanceBroadcastSettingsRevision()
	revision := s.broadcastSettingsRevision
	s.broadcastLiveSettingsEventForSession(body, data, r.Header.Get("X-ChzzkDock-Request-ID"), revision, session.channel, session.current)
	s.dockAccountMu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-ChzzkDock-Revision", revision)
	if fallback != "" {
		w.Header().Set("X-ChzzkDock-Fallback", fallback)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleChzzkWatchPartiesGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/watch-parties", cid)
	status, data, err := s.callChzzkCtx(r.Context(), "GET", path, nil, true)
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

func (s *Server) handleChzzkDropsCampaignsGet(w http.ResponseWriter, r *http.Request) {
	cid, ok := s.requireChannelID(w, r)
	if !ok {
		return
	}
	path := fmt.Sprintf("/manage/v1/channels/%s/drops/campaigns", cid)
	status, data, err := s.callChzzkCtx(r.Context(), "GET", path, nil, true)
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

func (s *Server) handleChzzkDropsMatchGet(w http.ResponseWriter, r *http.Request) {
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
		cid := s.resolveActiveChannelId()
		if cid == "" {
			respondOK(w, dropsMatchResponse{Supported: false})
			return
		}

		listPath := fmt.Sprintf("/manage/v1/channels/%s/drops/campaigns", cid)
		status, data, err := s.callChzzkCtx(r.Context(), "GET", listPath, nil, true)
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
	status, data, err := s.callChzzkCtx(r.Context(), "GET", detailPath, nil, false)
	if err != nil || status != http.StatusOK {
		detailPath = fmt.Sprintf("/service/v1/drops/campaigns/%d", matchedCampaignNo)
		status, data, err = s.callChzzkCtx(r.Context(), "GET", detailPath, nil, false)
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
