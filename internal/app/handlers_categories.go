package app

import (
	"chzzk-dock/internal/core"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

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
	"포지텍스":              "포지택스",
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

const categoryStatTTL = 10 * time.Second

func (s *Server) rememberCategoryStatsFromList(list []CleanCategory) {
	now := time.Now()
	s.catStatsMu.Lock()
	for id, entry := range s.catStatsCache {
		if now.Sub(entry.fetchedAt) > categoryStatTTL {
			delete(s.catStatsCache, id)
		}
	}
	for _, c := range list {
		if c.CategoryID == "" {
			continue
		}
		s.catStatsCache[c.CategoryID] = categoryStatEntry{
			OpenLiveCount:       c.OpenLiveCount,
			ConcurrentUserCount: c.ConcurrentUserCount,
			fetchedAt:           now,
		}
	}
	s.catStatsMu.Unlock()
}

func (s *Server) getCachedCategoryStat(catID string) (categoryStatEntry, bool) {
	if catID == "" {
		return categoryStatEntry{}, false
	}
	s.catStatsMu.RLock()
	entry, ok := s.catStatsCache[catID]
	s.catStatsMu.RUnlock()
	if !ok {
		return categoryStatEntry{}, false
	}
	if time.Since(entry.fetchedAt) > categoryStatTTL {
		s.catStatsMu.Lock()
		if cur, exists := s.catStatsCache[catID]; exists && time.Since(cur.fetchedAt) > categoryStatTTL {
			delete(s.catStatsCache, catID)
		}
		s.catStatsMu.Unlock()
		return categoryStatEntry{}, false
	}
	return entry, true
}

func (s *Server) fetchCategoryInfoStat(ctx context.Context, catType, catID string) (categoryStatEntry, bool) {
	catType = strings.TrimSpace(catType)
	catID = strings.TrimSpace(catID)
	if catType == "" || catID == "" || strings.Contains(catType, "/") || strings.Contains(catID, "/") {
		return categoryStatEntry{}, false
	}
	if cached, ok := s.getCachedCategoryStat(catID); ok {
		return cached, true
	}
	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	path := fmt.Sprintf("/service/v1/categories/%s/%s/info", url.PathEscape(catType), url.PathEscape(catID))
	status, data, err := s.callChzzkCtx(reqCtx, "GET", path, nil, false)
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
	s.catStatsMu.Lock()
	s.catStatsCache[catID] = entry
	s.catStatsMu.Unlock()
	return entry, true
}

const (
	chzzkRecommendedCategoriesPath = "/service/v1/categories/live?size=50"
	chzzkRecommendedCategoriesURL  = "https://api.chzzk.naver.com" + chzzkRecommendedCategoriesPath
)

func (s *Server) loadRecommendedCategories(ctx context.Context) ([]byte, error) {
	targetURL := chzzkRecommendedCategoriesURL
	if cached, found := core.GetCachedApiResponse("GET", targetURL); found {
		var cachedRes struct {
			Categories []CleanCategory `json:"categories"`
		}
		if json.Unmarshal(cached.Body, &cachedRes) == nil && len(cachedRes.Categories) > 0 {
			return cached.Body, nil
		}
	}

	status, data, err := s.callChzzkCtx(ctx, "GET", chzzkRecommendedCategoriesPath, nil, false)
	if err != nil || status != http.StatusOK {
		return nil, fmt.Errorf("치지직 API 응답 실패")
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
		return nil, fmt.Errorf("응답 파싱 실패")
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
	s.rememberCategoryStatsFromList(cleaned)

	respData := map[string]any{"code": 200, "categories": cleaned}
	b, _ := json.Marshal(respData)
	if len(b) > 0 {
		core.SetCachedApiResponse("GET", targetURL, b, http.StatusOK)
	}
	return b, nil
}

// 카테고리 검색 결과에 별칭과 시청자·방송 수를 보강한다. stats=0이면 캐시 밖 상세 통계를 조회하지 않는다.
func (s *Server) handleChzzkCategoriesSearchGet(w http.ResponseWriter, r *http.Request) {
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
	status, data, err := s.callChzzkCtx(r.Context(), "GET", path, nil, false)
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

	includeStats := r.URL.Query().Get("stats") != "0"
	// Ensure top-50 cache is warm so popular matches get stats with zero extra /info calls.
	_, _ = s.loadRecommendedCategories(r.Context())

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
		if stat, ok := s.getCachedCategoryStat(catID); ok {
			item["openLiveCount"] = stat.OpenLiveCount
			item["concurrentUserCount"] = stat.ConcurrentUserCount
		} else if includeStats && len(missing) < 6 && catType != "" {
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
				if stat, ok := s.fetchCategoryInfoStat(r.Context(), target.catType, target.catID); ok {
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

func (s *Server) handleChzzkCategoriesRecommendedGet(w http.ResponseWriter, r *http.Request) {
	cachedBytes, err := s.loadRecommendedCategories(r.Context())
	if err != nil {
		respondErr(w, http.StatusBadGateway, err.Error())
		return
	}
	sendBytes(w, cachedBytes, "application/json")
}

func (s *Server) handleChzzkCategoriesStatsGet(w http.ResponseWriter, r *http.Request) {
	rawItems := strings.TrimSpace(r.URL.Query().Get("items"))
	if rawItems == "" {
		respondOK(w, map[string]any{"code": 200, "stats": map[string]any{}})
		return
	}
	_, _ = s.loadRecommendedCategories(r.Context())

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
			if st, found := s.fetchCategoryInfoStat(r.Context(), t, id); found {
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
