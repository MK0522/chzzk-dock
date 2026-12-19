package main

import "sync"

// Serializes the local remote, hotkey, and automatic paths so each decision
// checks the latest state before sending a postpone request.
var adPostponeMu sync.Mutex

func (st *AdTimelineState) canPostpone() bool {
	return st != nil && st.IsLive && st.PostponeBlockedReason == "" &&
		st.RemainedPostponeCount != nil && *st.RemainedPostponeCount > 0
}

type adTimelineView struct {
	*AdTimelineState
	CanPostpone bool `json:"canPostpone"`
}

func adTimelineDisplay(st *AdTimelineState) *adTimelineView {
	if st == nil {
		return nil
	}
	return &adTimelineView{AdTimelineState: st, CanPostpone: st.canPostpone()}
}
