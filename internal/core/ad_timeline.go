package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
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

type AdTimelineView struct {
	*AdTimelineState
	CanPostpone bool `json:"canPostpone"`
}

func (st *AdTimelineState) CanPostpone() bool {
	return st != nil && st.IsLive && st.PostponeBlockedReason == "" &&
		st.RemainedPostponeCount != nil && *st.RemainedPostponeCount > 0
}

func AdTimelineDisplay(st *AdTimelineState) *AdTimelineView {
	if st == nil {
		return nil
	}
	return &AdTimelineView{AdTimelineState: st, CanPostpone: st.CanPostpone()}
}

func AdReminderToThresholdSec(adReminder string) (string, int) {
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

func NormalizeAdSeconds(val *int, field string) *int {
	if val == nil {
		return nil
	}
	v := *val
	if v > 86400 || v < -86400 {
		norm := v / 1000
		LogWarn("[AdHUD] 단위 이상 감지(%s=%d) -> 초 단위 정규화(%d)", field, v, norm)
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

func ClassifyAdTimelineState(st *AdTimelineState) {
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

func ParseAdTimelinePayload(channelID string, isLive bool, liveStatus string, adReminder string, threshold int, data []byte) (*AdTimelineState, error) {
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
		RemainedSecond:                   NormalizeAdSeconds(raw.Content.RemainedSecond, "remainedSecond"),
		RemainedPostponeCount:            raw.Content.RemainedPostponeCount,
		MaxPostponeCount:                 2,
		PostponeRechargingRemainedSecond: NormalizeAdSeconds(raw.Content.PostponeRechargingRemainedSecond, "postponeRechargingRemainedSecond"),
		ManualPlayCoolDown:               NormalizeAdSeconds(raw.Content.ManualPlayCoolDown, "manualPlayCoolDown"),
		AdControlType:                    raw.Content.AdControlType,
		PaidProductID:                    raw.Content.PaidProductID,
		AdList:                           raw.Content.AdList,
		AdReminder:                       adReminder,
		WarnThresholdSec:                 threshold,
		FetchedAt:                        time.Now().Unix(),
	}
	ClassifyAdTimelineState(st)
	return st, nil
}
