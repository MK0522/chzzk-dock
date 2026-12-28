package app

import (
	"context"

	"chzzk-dock/internal/core"
)

func (s *Server) fetchLiveStatusForDisplay(ctx context.Context, channel string) (*CleanLiveStatus, error) {
	account, generation := s.dockAccountSnapshot()
	return s.displayLiveStatusReads.Fetch(ctx, core.LiveStatusReadKey{
		Channel:    channel,
		Account:    account,
		Generation: generation,
	}, s.fetchLiveStatusWithCtx)
}
