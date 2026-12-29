package core

import "testing"

func TestAdTimelineParseAndClassify(t *testing.T) {
	intPtr := func(v int) *int { return &v }
	if got := NormalizeAdSeconds(intPtr(120000), "remainedSecond"); got == nil || *got != 120 {
		t.Fatalf("expected ms normalization to 120s, got %v", got)
	}

	raw := []byte(`{"content":{"remainedSecond":90000,"remainedPostponeCount":2,"adList":[{"ts":1,"adCount":1}]}}`)
	st, err := ParseAdTimelinePayload("cid-1", true, "OPEN", "FIVE_MINUTES_AGO", 300, raw)
	if err != nil {
		t.Fatalf("ParseAdTimelinePayload failed: %v", err)
	}
	if *st.RemainedSecond != 90 || st.State != "WARN_10M" || st.PostponeBlockedReason != "" || !st.CanPostpone() {
		t.Fatalf("unexpected parsed state: %+v", st)
	}

	for _, tc := range []struct {
		name      string
		mutate    func(*AdTimelineState)
		wantState string
		wantBlock string
	}{
		{"offline", func(s *AdTimelineState) { s.IsLive = false }, "OFFLINE", "OFFLINE"},
		{"playing", func(s *AdTimelineState) { s.RemainedSecond = intPtr(0); s.AdList = []AdTimelineItem{{TS: 1}} }, "PLAYING", "PLAYING"},
		{"urgent 10s", func(s *AdTimelineState) { s.RemainedSecond = intPtr(10) }, "URGENT_10S", "UNDER_1MIN"},
		{"integration control", func(s *AdTimelineState) { s.AdControlType = "INTEGRATION_CONTROL" }, "WARN_10M", "NOT_ALLOWED"},
		{"paid product", func(s *AdTimelineState) { s.PaidProductID = "prod-1" }, "WARN_10M", "NOT_ALLOWED"},
		{"exhausted", func(s *AdTimelineState) { s.RemainedPostponeCount = intPtr(0) }, "WARN_10M", "EXHAUSTED"},
		{"recharging", func(s *AdTimelineState) { s.PostponeRechargingRemainedSecond = intPtr(30) }, "WARN_10M", "RECHARGING"},
		{"no schedule", func(s *AdTimelineState) { s.RemainedSecond = nil }, "IDLE", "NO_SCHEDULE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &AdTimelineState{
				IsLive:                true,
				RemainedSecond:        intPtr(120),
				RemainedPostponeCount: intPtr(2),
				WarnThresholdSec:      300,
			}
			tc.mutate(s)
			ClassifyAdTimelineState(s)
			if s.State != tc.wantState || s.PostponeBlockedReason != tc.wantBlock {
				t.Fatalf("got state=%q block=%q, want %q/%q", s.State, s.PostponeBlockedReason, tc.wantState, tc.wantBlock)
			}
		})
	}
}
