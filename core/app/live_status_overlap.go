package app

import (
	"context"

	"chzzk-dock/core"
)

var displayLiveStatusReads core.LiveStatusReadGroup[CleanLiveStatus]

func fetchLiveStatusForDisplay(ctx context.Context, channel string) (*CleanLiveStatus, error) {
	account, generation := dockAccountSnapshot()
	return displayLiveStatusReads.Fetch(ctx, core.LiveStatusReadKey{
		Channel:    channel,
		Account:    account,
		Generation: generation,
	}, fetchLiveStatusWithCtx)
}
