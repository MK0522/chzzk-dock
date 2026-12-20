package app

import (
	"sync"

	"chzzk-dock/core"
)

// Serializes the local remote, hotkey, and automatic paths so each decision
// checks the latest state before sending a postpone request.
var adPostponeMu sync.Mutex

type adTimelineView = core.AdTimelineView

func adTimelineDisplay(st *AdTimelineState) *adTimelineView {
	return core.AdTimelineDisplay(st)
}
