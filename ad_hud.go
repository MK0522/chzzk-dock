package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"chzzk-dock/core"
)

type AdTimelineItem struct {
	TS      int64  `json:"ts"`
	AdCount int    `json:"adCount"`
	AdType  string `json:"adType,omitempty"`
}

type AdTimelineState struct {
	ChannelID                        string           `json:"channelId"`
	IsLive                           bool             `json:"isLive"`
	LiveStatus                       string           `json:"liveStatus"`
	RemainedSecond                   *int             `json:"remainedSecond"`
	RemainedPostponeCount            *int             `json:"remainedPostponeCount"`
	MaxPostponeCount                 int              `json:"maxPostponeCount"`
	PostponeRechargingRemainedSecond *int             `json:"postponeRechargingRemainedSecond"`
	ManualPlayCoolDown               *int             `json:"manualPlayCoolDown"`
	IsWaiting                        bool             `json:"isWaiting"`
	AdControlType                    string           `json:"adControlType,omitempty"`
	PaidProductID                    any              `json:"paidProductId,omitempty"`
	AdList                           []AdTimelineItem `json:"adList"`
	AdReminder                       string           `json:"adReminder"`
	WarnThresholdSec                 int              `json:"warnThresholdSec"`
	State                            string           `json:"state"`
	PostponeBlockedReason            string           `json:"postponeBlockedReason,omitempty"`
	FetchedAt                        int64            `json:"fetchedAt"`
}

type AdHudEvent struct {
	Type          string `json:"type"`
	State         string `json:"state,omitempty"`
	Reason        string `json:"reason,omitempty"`
	Title         string `json:"title,omitempty"`
	RemainingSec  *int   `json:"remainingSec"`
	PostponeCount *int   `json:"postponeCount"`
	MaxPostpone   int    `json:"maxPostpone,omitempty"`
	DurationSec   int    `json:"durationSec,omitempty"`
	Shake         bool   `json:"shake,omitempty"`
	Gen           uint64 `json:"gen,omitempty"`
	BgOpacity     int    `json:"bgOpacity"`
	CrispAccent   bool   `json:"crispAccent"`
	Preview       bool   `json:"preview,omitempty"`
}

type adReminderCacheEntry struct {
	reminder  string
	threshold int
	fetchedAt time.Time
}

var (
	adReminderMu    sync.Mutex
	adReminderCache = make(map[string]adReminderCacheEntry)
)

func adReminderToThresholdSec(adReminder string) (string, int) {
	switch strings.ToUpper(strings.TrimSpace(adReminder)) {
	case "TWO_MINUTES_AGO":
		return "TWO_MINUTES_AGO", 120
	case "OFF":
		return "OFF", 0
	case "FIVE_MINUTES_AGO":
		return "FIVE_MINUTES_AGO", 300
	default:
		return "FIVE_MINUTES_AGO", 300
	}
}

func fetchAdReminderSetting(ctx context.Context, channelID string) (string, int, error) {
	adReminderMu.Lock()
	if cached, ok := adReminderCache[channelID]; ok && time.Since(cached.fetchedAt) < 2*time.Minute {
		adReminderMu.Unlock()
		return cached.reminder, cached.threshold, nil
	}
	adReminderMu.Unlock()

	path := fmt.Sprintf("/manage/v1/channels/%s/live-ad-setting", channelID)
	status, data, err := callChzzkCtx(ctx, "GET", path, nil, true)
	if err != nil || status != http.StatusOK {
		if err != nil {
			core.LogWarn("[AdHUD] live-ad-setting 조회 실패(기본 5분 사용): status=%d err=%v", status, err)
		} else {
			core.LogWarn("[AdHUD] live-ad-setting 응답 오류(기본 5분 사용): status=%d body=%s", status, truncateLogBody(data, 200))
		}
		return "FIVE_MINUTES_AGO", 300, fmt.Errorf("live-ad-setting 조회 실패 (status=%d)", status)
	}

	var raw struct {
		Content struct {
			AdReminder string `json:"adReminder"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		core.LogWarn("[AdHUD] live-ad-setting 파싱 실패(기본 5분 사용): %v body=%s", err, truncateLogBody(data, 200))
		return "FIVE_MINUTES_AGO", 300, err
	}

	reminder, threshold := adReminderToThresholdSec(raw.Content.AdReminder)
	adReminderMu.Lock()
	adReminderCache[channelID] = adReminderCacheEntry{
		reminder:  reminder,
		threshold: threshold,
		fetchedAt: time.Now(),
	}
	adReminderMu.Unlock()
	return reminder, threshold, nil
}

func invalidateAdReminderCache(channelID string) {
	adReminderMu.Lock()
	if channelID == "" {
		clear(adReminderCache)
	} else {
		delete(adReminderCache, channelID)
	}
	adReminderMu.Unlock()
}

func normalizeAdSeconds(val *int, field string) *int {
	if val == nil {
		return nil
	}
	v := *val
	if v > 86400 || v < -86400 {
		norm := v / 1000
		core.LogWarn("[AdHUD] 단위 이상 감지(%s=%d) -> 초 단위 정규화(%d)", field, v, norm)
		return &norm
	}
	return &v
}

func hasNonEmptyPaidProduct(v any) bool {
	if v == nil {
		return false
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t) != ""
	case float64:
		return t != 0
	case int:
		return t != 0
	case bool:
		return t
	default:
		return true
	}
}

func classifyAdTimelineState(st *AdTimelineState) {
	if st == nil {
		return
	}
	if st.MaxPostponeCount <= 0 {
		st.MaxPostponeCount = 2
	}
	if !st.IsLive {
		st.State = "OFFLINE"
		st.PostponeBlockedReason = "OFFLINE"
		st.IsWaiting = false
		return
	}

	st.IsWaiting = st.PostponeRechargingRemainedSecond != nil && *st.PostponeRechargingRemainedSecond > 0

	switch {
	case st.RemainedSecond != nil && (*st.RemainedSecond < 0 || (*st.RemainedSecond == 0 && len(st.AdList) > 0)):
		st.State = "PLAYING"
	case st.RemainedSecond != nil && *st.RemainedSecond > 0 && *st.RemainedSecond <= 10:
		st.State = "URGENT_10S"
	case st.RemainedSecond != nil && st.WarnThresholdSec > 0 && *st.RemainedSecond > 10 && *st.RemainedSecond <= st.WarnThresholdSec:
		st.State = "WARN_10M"
	default:
		st.State = "IDLE"
	}

	switch {
	case st.State == "PLAYING":
		st.PostponeBlockedReason = "PLAYING"
	case strings.EqualFold(strings.TrimSpace(st.AdControlType), "INTEGRATION_CONTROL") || hasNonEmptyPaidProduct(st.PaidProductID):
		st.PostponeBlockedReason = "NOT_ALLOWED"
	case st.RemainedPostponeCount != nil && *st.RemainedPostponeCount <= 0:
		st.PostponeBlockedReason = "EXHAUSTED"
	case st.IsWaiting:
		st.PostponeBlockedReason = "RECHARGING"
	case st.RemainedSecond != nil && *st.RemainedSecond >= 0 && *st.RemainedSecond <= 60:
		st.PostponeBlockedReason = "UNDER_1MIN"
	case st.RemainedSecond == nil:
		st.PostponeBlockedReason = "NO_SCHEDULE"
	default:
		st.PostponeBlockedReason = ""
	}
}

func fetchLiveStatusWithCtx(ctx context.Context, channelID string) (*CleanLiveStatus, error) {
	status, data, err := callChzzkCtx(ctx, "GET", fmt.Sprintf("/polling/v2/channels/%s/live-status", channelID), nil, false)
	if err != nil {
		return nil, fmt.Errorf("라이브 상태 조회 실패: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("라이브 상태 조회 실패 (HTTP %d)", status)
	}
	var raw struct {
		Content struct {
			Status              string `json:"status"`
			ConcurrentUserCount int    `json:"concurrentUserCount"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("라이브 상태 파싱 실패: %w", err)
	}
	isOpen := strings.ToUpper(raw.Content.Status) == "OPEN"
	return &CleanLiveStatus{
		Status:              raw.Content.Status,
		IsLive:              isOpen,
		ConcurrentUserCount: raw.Content.ConcurrentUserCount,
	}, nil
}

func parseAdTimelinePayload(channelID string, isLive bool, liveStatus string, adReminder string, threshold int, data []byte) (*AdTimelineState, error) {
	var raw struct {
		Content struct {
			RemainedSecond                   *int             `json:"remainedSecond"`
			RemainedPostponeCount            *int             `json:"remainedPostponeCount"`
			PostponeRechargingRemainedSecond *int             `json:"postponeRechargingRemainedSecond"`
			ManualPlayCoolDown               *int             `json:"manualPlayCoolDown"`
			AdControlType                    string           `json:"adControlType"`
			PaidProductID                    any              `json:"paidProductId"`
			AdList                           []AdTimelineItem `json:"adList"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("ad-timeline 파싱 실패: %w", err)
	}
	if raw.Content.AdList == nil {
		raw.Content.AdList = []AdTimelineItem{}
	}
	st := &AdTimelineState{
		ChannelID:                        channelID,
		IsLive:                           isLive,
		LiveStatus:                       liveStatus,
		RemainedSecond:                   normalizeAdSeconds(raw.Content.RemainedSecond, "remainedSecond"),
		RemainedPostponeCount:            raw.Content.RemainedPostponeCount,
		MaxPostponeCount:                 2,
		PostponeRechargingRemainedSecond: normalizeAdSeconds(raw.Content.PostponeRechargingRemainedSecond, "postponeRechargingRemainedSecond"),
		ManualPlayCoolDown:               normalizeAdSeconds(raw.Content.ManualPlayCoolDown, "manualPlayCoolDown"),
		AdControlType:                    raw.Content.AdControlType,
		PaidProductID:                    raw.Content.PaidProductID,
		AdList:                           raw.Content.AdList,
		AdReminder:                       adReminder,
		WarnThresholdSec:                 threshold,
		FetchedAt:                        time.Now().Unix(),
	}
	classifyAdTimelineState(st)
	return st, nil
}

func fetchAdTimelineState(ctx context.Context, channelID string) (*AdTimelineState, string, error) {
	return fetchAdTimelineWithLiveStatus(ctx, channelID, fetchLiveStatusWithCtx)
}

func fetchAdTimelineForDisplay(ctx context.Context, channelID string) (*AdTimelineState, string, error) {
	return fetchAdTimelineWithLiveStatus(ctx, channelID, fetchLiveStatusForDisplay)
}

func fetchAdTimelineWithLiveStatus(ctx context.Context, channelID string, fetchLive func(context.Context, string) (*CleanLiveStatus, error)) (*AdTimelineState, string, error) {
	liveSt, err := fetchLive(ctx, channelID)
	if err != nil {
		return nil, "", err
	}
	reminder, threshold, _ := fetchAdReminderSetting(ctx, channelID)
	if !liveSt.IsLive {
		st := &AdTimelineState{
			ChannelID:        channelID,
			IsLive:           false,
			LiveStatus:       liveSt.Status,
			MaxPostponeCount: 2,
			AdList:           []AdTimelineItem{},
			AdReminder:       reminder,
			WarnThresholdSec: threshold,
			FetchedAt:        time.Now().Unix(),
		}
		classifyAdTimelineState(st)
		return st, "", nil
	}

	path := fmt.Sprintf("/manage/v2/channels/%s/ad-timeline", channelID)
	status, data, err := callChzzkCtx(ctx, "GET", path, nil, true)
	if err != nil {
		return nil, "", fmt.Errorf("ad-timeline 조회 실패: %w", err)
	}
	if status != http.StatusOK {
		return nil, truncateLogBody(data, 300), fmt.Errorf("ad-timeline 조회 실패 (HTTP %d)", status)
	}

	st, err := parseAdTimelinePayload(channelID, true, liveSt.Status, reminder, threshold, data)
	if err != nil {
		return nil, truncateLogBody(data, 400), err
	}
	return st, truncateLogBody(data, 400), nil
}

func truncateLogBody(data []byte, limit int) string {
	s := strings.TrimSpace(string(data))
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "...(truncated)"
}

func formatIntPtrLog(p *int) string {
	if p == nil {
		return "nil"
	}
	return strconv.Itoa(*p)
}

func adSlotKey(st *AdTimelineState, now time.Time) string {
	if st == nil || !st.IsLive {
		return ""
	}
	if len(st.AdList) > 0 && st.AdList[0].TS > 0 {
		return fmt.Sprintf("ts:%d", st.AdList[0].TS)
	}
	if st.RemainedSecond != nil {
		target := (now.Unix() + int64(*st.RemainedSecond)) / 90
		return fmt.Sprintf("approx:%d", target)
	}
	return ""
}

type AdMonitor struct {
	mu                     sync.Mutex
	started                bool
	wakeCh                 chan struct{}
	lastPollAt             time.Time
	lastLiveChannel        string
	lastState              string
	lastBlockedReason      string
	lastCountStr           string
	lastRawLogged          bool
	cached                 *AdTimelineState
	cachedAt               time.Time
	warnedSlots            map[string]bool
	urgentSlots            map[string]bool
	playingSlots           map[string]bool
	playingHudActive       bool
	autoPostponing         bool
	autoPostponeRetryAfter time.Time
	pendingPreview         *AdHudEvent
	pendingPreviewAt       time.Time
	hotkeyBusy             bool
	gen                    atomic.Uint64
}

var globalAdMonitor = &AdMonitor{
	wakeCh:       make(chan struct{}, 1),
	warnedSlots:  make(map[string]bool),
	urgentSlots:  make(map[string]bool),
	playingSlots: make(map[string]bool),
}

func (m *AdMonitor) Start() {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.mu.Unlock()

	core.LogInfo("[AdHUD] AdMonitor 워커 시작")
	go m.loop()
}

func (m *AdMonitor) NotifyConfigChanged() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

func (m *AdMonitor) NotifyExternalPostpone(st *AdTimelineState) {
	if st == nil {
		return
	}
	m.mu.Lock()
	m.cached = st
	m.cachedAt = time.Now()
	m.mu.Unlock()
}

func (m *AdMonitor) BroadcastConfig(layer core.OverlayLayer) {
	ev := AdHudEvent{
		Type:        "config",
		BgOpacity:   effectiveHudBgOpacity(layer),
		CrispAccent: layer.EffectiveCrispAccent(),
		DurationSec: layer.EffectiveHudDurationSec(),
	}
	if b, err := json.Marshal(ev); err == nil {
		broadcastDockEvent("ad-hud", string(b))
	}
}

func (m *AdMonitor) BroadcastLiveHudConfig(bgOpacity int, crispAccent bool) {
	layer, _ := findAdHudLayer()
	if bgOpacity < 0 || bgOpacity > 100 {
		bgOpacity = effectiveHudBgOpacity(layer)
	}
	ev := AdHudEvent{
		Type:        "config",
		BgOpacity:   bgOpacity,
		CrispAccent: crispAccent,
	}
	if b, err := json.Marshal(ev); err == nil {
		broadcastDockEvent("ad-hud", string(b))
	}
}

func effectiveHudBgOpacity(layer core.OverlayLayer) int {
	if layer.BackgroundOpacity != nil {
		return min(max(*layer.BackgroundOpacity, 0), 100)
	}
	return 80
}

func findAdHudLayer() (core.OverlayLayer, bool) {
	layers, err := core.LoadOverlayLayers()
	if err != nil {
		return core.OverlayLayer{}, false
	}
	for _, l := range layers {
		if l.IsAdHud() {
			return l, true
		}
	}
	return core.OverlayLayer{}, false
}

func (m *AdMonitor) dispatchHudEvent(ev AdHudEvent) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	core.LogInfo("[AdHUD] HUD 표시 (type=%s state=%s reason=%s title=%q rem=%s count=%s dur=%ds shake=%t gen=%d preview=%t)",
		ev.Type, ev.State, ev.Reason, ev.Title, formatIntPtrLog(ev.RemainingSec), formatIntPtrLog(ev.PostponeCount), ev.DurationSec, ev.Shake, ev.Gen, ev.Preview)
	broadcastDockEvent("ad-hud", string(b))
}

func (m *AdMonitor) emitHud(ev AdHudEvent, layer core.OverlayLayer) {
	ev.Gen = m.gen.Add(1)
	if !ev.Preview && ev.BgOpacity < 0 && layer.ID != "" {
		ev.BgOpacity = effectiveHudBgOpacity(layer)
	}
	if ev.BgOpacity < 0 {
		ev.BgOpacity = 80
	}
	if layer.ID != "" && !ev.Preview {
		ev.CrispAccent = layer.EffectiveCrispAccent()
	}
	m.dispatchHudEvent(ev)
}

func (m *AdMonitor) loop() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	active := m.tick(false)
	if !active {
		ticker.Stop()
	}

	for {
		select {
		case <-ticker.C:
			if !m.tick(false) {
				ticker.Stop()
			}
		case <-m.wakeCh:
			if m.tick(true) {
				ticker.Reset(1 * time.Second)
			} else {
				ticker.Stop()
			}
		}
	}
}

func (m *AdMonitor) tick(forced bool) bool {
	layer, exists := findAdHudLayer()
	if !exists || !layer.Enabled {
		m.resetLiveTracking()
		return false
	}
	cid := resolveActiveChannelId()
	if cid == "" {
		m.resetLiveTracking()
		return true
	}

	now := time.Now()
	m.mu.Lock()
	pollInterval := 15 * time.Second
	if m.cached != nil && m.cached.IsLive && m.cached.State == "PLAYING" {
		pollInterval = 3 * time.Second
	}
	due := forced || m.lastPollAt.IsZero() || now.Sub(m.lastPollAt) >= pollInterval
	if due {
		m.lastPollAt = now
	}
	m.mu.Unlock()

	if due {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		fetch := fetchAdTimelineForDisplay
		// An automatic action or a forced refresh must use its own fresh read.
		if forced || layer.AutoDelayFirst {
			fetch = fetchAdTimelineState
		}
		st, rawSnippet, err := fetch(ctx, cid)
		cancel()
		if err != nil {
			core.LogWarn("[AdHUD] 폴링 실패 (cid=%s): %v %s", cid, err, rawSnippet)
			return true
		}
		m.ingestTimeline(st, rawSnippet, layer, now)
		return true
	}

	// Local 1-second progression between API polls
	m.mu.Lock()
	var localCopy *AdTimelineState
	if m.cached != nil && m.cached.IsLive && !m.cachedAt.IsZero() {
		elapsed := int(now.Sub(m.cachedAt).Seconds())
		if elapsed > 0 && m.cached.RemainedSecond != nil {
			rem := *m.cached.RemainedSecond - elapsed
			cp := *m.cached
			cp.RemainedSecond = &rem
			if m.cached.PostponeRechargingRemainedSecond != nil && *m.cached.PostponeRechargingRemainedSecond > 0 {
				rch := max(0, *m.cached.PostponeRechargingRemainedSecond-elapsed)
				cp.PostponeRechargingRemainedSecond = &rch
			}
			classifyAdTimelineState(&cp)
			localCopy = &cp
		}
	}
	m.mu.Unlock()

	if localCopy != nil {
		m.evaluateTransitions(localCopy, layer, now)
	}
	return true
}

func (m *AdMonitor) resetSlotTrackingLocked() {
	m.autoPostponing = false
	m.autoPostponeRetryAfter = time.Time{}
	clear(m.warnedSlots)
	clear(m.urgentSlots)
	clear(m.playingSlots)
}

func (m *AdMonitor) resetLiveTracking() {
	m.mu.Lock()
	shouldHide := m.playingHudActive
	if m.cached != nil || m.lastState != "" || shouldHide {
		m.cached = nil
		m.lastState = ""
		m.lastBlockedReason = ""
		m.lastCountStr = ""
		m.lastLiveChannel = ""
		m.lastRawLogged = false
		m.playingHudActive = false
		m.resetSlotTrackingLocked()
	}
	m.mu.Unlock()
	if shouldHide {
		layer, _ := findAdHudLayer()
		m.emitHud(AdHudEvent{Type: "hide"}, layer)
	}
}

func (m *AdMonitor) ingestTimeline(st *AdTimelineState, rawSnippet string, layer core.OverlayLayer, now time.Time) {
	if !st.IsLive {
		m.mu.Lock()
		wasLive := m.lastState != "" && m.lastState != "OFFLINE"
		shouldHide := m.playingHudActive
		m.cached = st
		m.cachedAt = now
		m.lastState = "OFFLINE"
		m.lastBlockedReason = "OFFLINE"
		m.lastCountStr = ""
		m.playingHudActive = false
		m.lastRawLogged = false
		m.resetSlotTrackingLocked()
		m.mu.Unlock()
		if shouldHide {
			m.emitHud(AdHudEvent{Type: "hide"}, layer)
		}
		if wasLive {
			core.LogInfo("[AdHUD] 방송 오프라인 전환 감지 -> 세션 락 초기화")
		}
		return
	}

	m.mu.Lock()
	if m.lastLiveChannel != "" && m.lastLiveChannel != st.ChannelID {
		m.resetSlotTrackingLocked()
	}
	shouldHide := m.playingHudActive && st.State != "PLAYING"
	if shouldHide {
		m.playingHudActive = false
	}
	m.lastLiveChannel = st.ChannelID
	m.cached = st
	m.cachedAt = now

	countStr := formatIntPtrLog(st.RemainedPostponeCount)
	rechargeStr := formatIntPtrLog(st.PostponeRechargingRemainedSecond)
	stateChanged := !m.lastRawLogged || m.lastState != st.State || m.lastBlockedReason != st.PostponeBlockedReason || m.lastCountStr != countStr
	if stateChanged {
		m.lastRawLogged = true
		m.lastState = st.State
		m.lastBlockedReason = st.PostponeBlockedReason
		m.lastCountStr = countStr
	}
	m.mu.Unlock()

	if shouldHide {
		m.emitHud(AdHudEvent{Type: "hide"}, layer)
	}

	if stateChanged && rawSnippet != "" {
		core.LogInfo("[AdHUD] 타임라인 갱신 state=%s blocked=%q rem=%s count=%s recharge=%s ctrl=%q reminder=%s(%ds) adList=%d raw=%s",
			st.State, st.PostponeBlockedReason, formatIntPtrLog(st.RemainedSecond), countStr, rechargeStr,
			st.AdControlType, st.AdReminder, st.WarnThresholdSec, len(st.AdList), rawSnippet)
	}

	m.evaluateTransitions(st, layer, now)
}

func (m *AdMonitor) evaluateTransitions(st *AdTimelineState, layer core.OverlayLayer, now time.Time) {
	if st == nil || !st.IsLive {
		return
	}
	slot := adSlotKey(st, now)
	if slot == "" {
		return
	}

	// Event-triggered auto-delay: fires immediately when postponing is eligible (drains up to remaining count).
	m.mu.Lock()
	if !layer.AutoDelayFirst {
		m.autoPostponeRetryAfter = time.Time{}
		m.mu.Unlock()
	} else {
		eligible := st.canPostpone()
		shouldStart := eligible && !m.autoPostponing && (m.autoPostponeRetryAfter.IsZero() || !now.Before(m.autoPostponeRetryAfter))
		if shouldStart {
			m.autoPostponing = true
		}
		m.mu.Unlock()
		if shouldStart {
			core.LogInfo("[AdHUD] 자동 연기 이벤트 트리거 (rem=%s count=%d) -> 연속 postpone 자동 호출",
				formatIntPtrLog(st.RemainedSecond), *st.RemainedPostponeCount)
			go m.executeAutoPostponeLoop(st.ChannelID, layer, st)
			return
		}
	}

	var eventToEmit *AdHudEvent
	m.mu.Lock()
	switch st.State {
	case "WARN_10M":
		if !m.warnedSlots[slot] {
			m.warnedSlots[slot] = true
			if layer.Alerts.Warn10mEnabled() {
				ev := buildStateHudEvent(st, layer)
				eventToEmit = &ev
			}
		}
	case "URGENT_10S":
		if !m.urgentSlots[slot] {
			m.urgentSlots[slot] = true
			if layer.Alerts.Urgent10sEnabled() {
				ev := buildStateHudEvent(st, layer)
				eventToEmit = &ev
			}
		}
	case "PLAYING":
		if !m.playingSlots[slot] {
			m.playingSlots[slot] = true
			if layer.Alerts.PlayingEnabled() {
				ev := buildStateHudEvent(st, layer)
				m.playingHudActive = true
				eventToEmit = &ev
			}
		}
	}
	m.mu.Unlock()

	if eventToEmit != nil {
		m.emitHud(*eventToEmit, layer)
	}
}

func buildStateHudEvent(st *AdTimelineState, layer core.OverlayLayer) AdHudEvent {
	ev := AdHudEvent{
		Type:          "show",
		State:         st.State,
		RemainingSec:  st.RemainedSecond,
		PostponeCount: st.RemainedPostponeCount,
		MaxPostpone:   st.MaxPostponeCount,
		DurationSec:   layer.EffectiveHudDurationSec(),
		BgOpacity:     effectiveHudBgOpacity(layer),
		CrispAccent:   layer.EffectiveCrispAccent(),
	}
	switch st.State {
	case "URGENT_10S":
		ev.Title = "곧 광고"
	case "PLAYING":
		ev.Title = "광고 재생중"
		ev.DurationSec = 0
		ev.RemainingSec = nil
	default:
		ev.Title = "중간광고"
	}
	return ev
}

func buildBlockedHudEvent(st *AdTimelineState, layer core.OverlayLayer) AdHudEvent {
	ev := AdHudEvent{
		Type:          "show",
		State:         "BLOCKED",
		Reason:        st.PostponeBlockedReason,
		RemainingSec:  st.RemainedSecond,
		PostponeCount: st.RemainedPostponeCount,
		MaxPostpone:   st.MaxPostponeCount,
		DurationSec:   layer.EffectiveHudDurationSec(),
		Shake:         true,
		BgOpacity:     effectiveHudBgOpacity(layer),
		CrispAccent:   layer.EffectiveCrispAccent(),
	}
	switch st.PostponeBlockedReason {
	case "PLAYING":
		ev.State = "PLAYING"
		ev.Title = "광고 재생중"
		ev.RemainingSec = nil
		ev.DurationSec = 4
	case "UNDER_1MIN":
		if st.RemainedSecond != nil && *st.RemainedSecond <= 10 {
			ev.State = "URGENT_10S"
			ev.Title = "곧 광고"
		} else {
			ev.Title = "1분 미만 연기불가"
		}
	case "RECHARGING":
		ev.Title = "미루기 대기"
		if st.PostponeRechargingRemainedSecond != nil {
			ev.RemainingSec = st.PostponeRechargingRemainedSecond
		}
	case "EXHAUSTED":
		if st.State == "URGENT_10S" {
			ev.State = "URGENT_10S"
			ev.Title = "곧 광고"
		} else {
			ev.Title = "연기 횟수 소진"
		}
	case "NOT_ALLOWED":
		ev.Title = "연기 불가 방송"
		ev.RemainingSec = nil
	case "OFFLINE":
		ev.Title = "방송 오프라인"
		ev.RemainingSec = nil
		ev.DurationSec = 4
	default:
		ev.Title = "예정된 광고 없음"
		ev.RemainingSec = nil
		ev.DurationSec = 4
	}
	return ev
}

func (m *AdMonitor) HandlePostponeHotkey() {
	m.mu.Lock()
	if m.hotkeyBusy {
		m.mu.Unlock()
		core.LogInfo("[AdHUD] 단축키 중복 입력 무시 (처리 중)")
		return
	}
	m.hotkeyBusy = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.hotkeyBusy = false
		m.mu.Unlock()
	}()

	layer, _ := findAdHudLayer()
	cid := resolveActiveChannelId()
	core.LogInfo("[AdHUD] 미루기 단축키 입력 수신 (cid=%s layerFound=%t layerEnabled=%t)", cid, layer.ID != "", layer.Enabled)
	if cid == "" {
		core.LogWarn("[AdHUD] 미루기 단축키 실패: 로그인된 채널이 없습니다.")
		return
	}

	if !adPostponeMu.TryLock() {
		return
	}
	defer adPostponeMu.Unlock()
	request, current := partySession(cid)
	if !current() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	st, rawSnippet, err := fetchAdTimelineState(ctx, cid)
	cancel()
	if err != nil {
		core.LogWarn("[AdHUD] 단축키 ad-timeline 조회 실패: %v %s", err, rawSnippet)
		errEv := AdHudEvent{
			Type:        "show",
			State:       "BLOCKED",
			Reason:      "API_ERROR",
			Title:       "광고 상태 확인 실패",
			DurationSec: 4,
			Shake:       true,
			BgOpacity:   effectiveHudBgOpacity(layer),
			CrispAccent: layer.EffectiveCrispAccent(),
		}
		m.emitHud(errEv, layer)
		return
	}

	m.mu.Lock()
	m.cached = st
	m.cachedAt = time.Now()
	m.mu.Unlock()

	if !st.canPostpone() {
		core.LogInfo("[AdHUD] 미루기 불가 판정 (reason=%s state=%s rem=%s count=%s recharge=%s) -> 횟수 차감 없이 흔들림",
			st.PostponeBlockedReason, st.State, formatIntPtrLog(st.RemainedSecond),
			formatIntPtrLog(st.RemainedPostponeCount), formatIntPtrLog(st.PostponeRechargingRemainedSecond))
		ev := buildBlockedHudEvent(st, layer)
		m.emitHud(ev, layer)
		return
	}

	m.executePostpone(cid, layer, st, false, request, current)
}

func (m *AdMonitor) executePostpone(cid string, layer core.OverlayLayer, prev *AdTimelineState, isAuto bool, request core.PartyRequest, current func() bool) (*AdTimelineState, bool) {
	if !current() || !prev.canPostpone() {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	path := fmt.Sprintf("/manage/v2/channels/%s/live-ad-schedule/postpone", cid)
	status, respData, err := core.RequestManagementJSON(ctx, request, "POST", path, nil)
	if !current() {
		return nil, false
	}
	if err != nil || status < 200 || status >= 300 {
		core.LogWarn("[AdHUD] postpone API 실패 (auto=%t status=%d err=%v body=%s)", isAuto, status, err, truncateLogBody(respData, 300))
		if !isAuto {
			failEv := AdHudEvent{
				Type:          "show",
				State:         "BLOCKED",
				Reason:        "POSTPONE_FAILED",
				Title:         "미루기 요청 실패",
				PostponeCount: prev.RemainedPostponeCount,
				MaxPostpone:   prev.MaxPostponeCount,
				DurationSec:   4,
				Shake:         true,
				BgOpacity:     effectiveHudBgOpacity(layer),
				CrispAccent:   layer.EffectiveCrispAccent(),
			}
			m.emitHud(failEv, layer)
		}
		return nil, false
	}

	core.LogInfo("[AdHUD] postpone API 성공 (auto=%t status=%d body=%s)", isAuto, status, truncateLogBody(respData, 200))
	time.Sleep(250 * time.Millisecond)

	reCtx, reCancel := context.WithTimeout(context.Background(), 5*time.Second)
	after, rawAfter, reErr := fetchAdTimelineState(reCtx, cid)
	reCancel()
	if !current() {
		return nil, false
	}

	postponeCount := prev.RemainedPostponeCount
	maxPostpone := prev.MaxPostponeCount
	remSec := prev.RemainedSecond
	if reErr == nil && after != nil {
		// Handle brief server lag if postpone count hasn't decremented yet.
		if prev.RemainedPostponeCount != nil && after.RemainedPostponeCount != nil && *after.RemainedPostponeCount >= *prev.RemainedPostponeCount {
			optimistic := max(0, *prev.RemainedPostponeCount-1)
			core.LogWarn("[AdHUD] postpone 직후 재조회 반영 지연 감지 (prevCount=%d afterCount=%d) -> 화면 표시 %d",
				*prev.RemainedPostponeCount, *after.RemainedPostponeCount, optimistic)
			postponeCount = &optimistic
			after.RemainedPostponeCount = &optimistic
		} else {
			postponeCount = after.RemainedPostponeCount
		}

		m.mu.Lock()
		m.cached = after
		m.cachedAt = time.Now()
		m.mu.Unlock()
		maxPostpone = after.MaxPostponeCount
		remSec = after.RemainedSecond
		core.LogInfo("[AdHUD] postpone 후 재조회 완료 state=%s rem=%s count=%s recharge=%s raw=%s",
			after.State, formatIntPtrLog(after.RemainedSecond), formatIntPtrLog(after.RemainedPostponeCount),
			formatIntPtrLog(after.PostponeRechargingRemainedSecond), rawAfter)
	} else {
		core.LogWarn("[AdHUD] postpone 후 ad-timeline 재조회 실패: %v", reErr)
		if prev.RemainedPostponeCount != nil {
			optimistic := max(0, *prev.RemainedPostponeCount-1)
			postponeCount = &optimistic
		}
	}

	if !isAuto && (layer.ID == "" || layer.Alerts.PostponedEnabled()) {
		m.emitPostponed(layer, 10, remSec, postponeCount, maxPostpone)
	}
	return after, true
}

func (m *AdMonitor) executeAutoPostponeLoop(cid string, layer core.OverlayLayer, initial *AdTimelineState) {
	defer func() {
		m.mu.Lock()
		m.autoPostponing = false
		m.mu.Unlock()
	}()

	if !adPostponeMu.TryLock() {
		return
	}
	defer adPostponeMu.Unlock()
	request, current := partySession(cid)
	if !current() || !initial.canPostpone() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	cur, _, err := fetchAdTimelineState(ctx, cid)
	cancel()
	if err != nil || !current() || !cur.canPostpone() {
		return
	}
	// Reject an actual slot change, but don't use the rounded fallback key as
	// proof that the fresh response describes a different slot.
	if len(cur.AdList) > 0 && len(initial.AdList) > 0 &&
		cur.AdList[0].TS > 0 && initial.AdList[0].TS > 0 && cur.AdList[0].TS != initial.AdList[0].TS {
		return
	}
	maxCalls := 2
	if cur != nil && cur.RemainedPostponeCount != nil && *cur.RemainedPostponeCount < maxCalls {
		maxCalls = *cur.RemainedPostponeCount
	}

	succeeded := 0
	for i := 0; i < maxCalls; i++ {
		if i > 0 {
			time.Sleep(400 * time.Millisecond)
		}
		after, ok := m.executePostpone(cid, layer, cur, true, request, current)
		if !ok {
			m.mu.Lock()
			m.autoPostponeRetryAfter = time.Now().Add(60 * time.Second)
			m.mu.Unlock()
			break
		}
		succeeded++
		if after == nil {
			break
		}
		cur = after
		if !after.canPostpone() {
			break
		}
	}

	if succeeded > 0 && (layer.ID == "" || layer.Alerts.PostponedEnabled()) {
		var remSec, postponeCount *int
		maxPostpone := 2
		if cur != nil {
			remSec = cur.RemainedSecond
			postponeCount = cur.RemainedPostponeCount
			maxPostpone = cur.MaxPostponeCount
		}
		m.emitPostponed(layer, succeeded*10, remSec, postponeCount, maxPostpone)
	}
}

func (m *AdMonitor) emitPostponed(layer core.OverlayLayer, minutes int, remaining, count *int, limit int) {
	m.emitHud(AdHudEvent{
		Type:          "show",
		State:         "POSTPONED",
		Title:         fmt.Sprintf("%d분 연기됨", minutes),
		RemainingSec:  remaining,
		PostponeCount: count,
		MaxPostpone:   limit,
		DurationSec:   3,
		BgOpacity:     effectiveHudBgOpacity(layer),
		CrispAccent:   layer.EffectiveCrispAccent(),
	}, layer)
}

func (m *AdMonitor) TriggerPreview(previewState string, bgOpacity int, durationSec int, crispAccent bool) error {
	layer, _ := findAdHudLayer()
	if durationSec < 5 || durationSec > 10 {
		durationSec = 7
	}
	if bgOpacity < 0 || bgOpacity > 100 {
		bgOpacity = effectiveHudBgOpacity(layer)
	}

	cnt2, cnt1, cnt0 := 2, 1, 0
	rem5m, rem8s, rem10m := 298, 8, 600
	ev := AdHudEvent{
		Type:        "show",
		MaxPostpone: 2,
		DurationSec: durationSec,
		BgOpacity:   bgOpacity,
		CrispAccent: crispAccent,
		Preview:     true,
	}
	switch previewState {
	case "warn10m":
		ev.State = "WARN_10M"
		ev.Title = "중간광고"
		ev.RemainingSec = &rem5m
		ev.PostponeCount = &cnt2
	case "urgent10s":
		ev.State = "URGENT_10S"
		ev.Title = "곧 광고"
		ev.RemainingSec = &rem8s
		ev.PostponeCount = &cnt1
	case "postponed":
		ev.State = "POSTPONED"
		ev.Title = "10분 연기됨"
		ev.RemainingSec = &rem10m
		ev.PostponeCount = &cnt1
		ev.DurationSec = 3
	case "playing":
		ev.State = "PLAYING"
		ev.Title = "광고 재생중"
		ev.DurationSec = 4
	case "shake":
		ev.State = "BLOCKED"
		ev.Reason = "EXHAUSTED"
		ev.Title = "연기 횟수 소진"
		ev.RemainingSec = &rem5m
		ev.PostponeCount = &cnt0
		ev.Shake = true
	default:
		return fmt.Errorf("알 수 없는 미리보기 상태: %s", previewState)
	}

	core.LogInfo("[AdHUD] 설정 미리보기 실행 (state=%s)", previewState)
	ev.Gen = m.gen.Add(1)
	m.mu.Lock()
	evCopy := ev
	m.pendingPreview = &evCopy
	m.pendingPreviewAt = time.Now()
	m.mu.Unlock()

	m.dispatchHudEvent(ev)
	return nil
}

func (m *AdMonitor) ClearPendingPreview() {
	m.mu.Lock()
	m.pendingPreview = nil
	m.pendingPreviewAt = time.Time{}
	m.mu.Unlock()
}

func (m *AdMonitor) GetPendingPreview() *AdHudEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pendingPreview == nil {
		return nil
	}
	if time.Since(m.pendingPreviewAt) > 12*time.Second {
		m.pendingPreview = nil
		m.pendingPreviewAt = time.Time{}
		return nil
	}
	cp := *m.pendingPreview
	m.pendingPreview = nil
	m.pendingPreviewAt = time.Time{}
	return &cp
}

func handleChzzkAdHudPendingPreviewGet(w http.ResponseWriter, r *http.Request) {
	if ev := globalAdMonitor.GetPendingPreview(); ev != nil {
		respondOK(w, ev)
		return
	}
	respondOK(w, map[string]any{"type": "none"})
}
