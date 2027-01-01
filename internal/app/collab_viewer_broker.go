package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"

	"chzzk-dock/internal/core"
)

func (s *Server) collabPublicRoomLookup(ctx context.Context, channel string, detail bool) (int, []byte, error) {
	if !core.ValidCollabChannelID(channel) {
		return http.StatusBadRequest, nil, nil
	}
	path := "/polling/v2/channels/" + channel + "/live-status"
	if detail {
		path = "/service/v3/channels/" + channel + "/live-detail"
	}
	return s.callChzzkCtx(ctx, http.MethodGet, path, nil, false)
}

func (s *Server) collabViewerNonce() (string, error) {
	s.collabViewerNonceOnce.Do(func() {
		var key [32]byte
		if _, err := rand.Read(key[:]); err != nil {
			s.collabViewerNonceErr = err
			return
		}
		s.collabViewerNonceVal = hex.EncodeToString(key[:])
	})
	return s.collabViewerNonceVal, s.collabViewerNonceErr
}

// Call with activeChannelIDLock held. Invalidate old streams immediately,
// including a sign-out/sign-in round trip ending on the same channel.
func (s *Server) advanceDockAccountRevisionLocked() {
	s.cachedAccountRevision++
	s.subscriptionAvailable = nil
	s.subscriptionGrade = ""
	s.collabPartyCache.Lock()
	if s.collabPartyCache.cancelRefresh != nil {
		s.collabPartyCache.cancelRefresh()
		s.collabPartyCache.cancelRefresh = nil
	}
	s.collabPartyCache.Unlock()
	s.collabViewerHub.SetRoster(core.CollabViewerScope{Owner: s.cachedActiveChannelID, Generation: s.cachedAccountRevision}, core.PublicCollabView{})
}

// Called with collabSettingsMu held, so an older settings read cannot restore
// a removed channel after a newer read/save has taken effect.
func (s *Server) syncViewerRosterLocked(ctx context.Context, settings *core.CollabSettings) core.PublicCollabView {
	return s.syncViewerRosterSnapshotLocked(ctx, settings, true)
}

func (s *Server) syncViewerRosterSnapshotLocked(ctx context.Context, settings *core.CollabSettings, refreshParty bool) core.PublicCollabView {
	id, g := s.dockAccountSnapshot()
	roster := s.publicRosterSnapshot(ctx, settings.Auto, refreshParty)
	s.activeChannelIDLock.RLock()
	defer s.activeChannelIDLock.RUnlock()
	if s.cachedActiveChannelID != id || s.cachedAccountRevision != g || (roster.Own != nil && roster.Own.ID != id) {
		return core.PublicCollabView{}
	}
	view := s.cachedCollabView(settings, roster)
	view.AccountGeneration, view.RosterNotice = g, roster.Notice
	s.collabViewerHub.SetRoster(core.CollabViewerScope{Owner: id, Generation: g}, view)
	return view
}

// Use the same full, authorized roster as the renderer. Opening a window early
// may start known sockets, but does not prefetch party membership or profiles.
func (s *Server) warmCollabViewerOpen(owner string) (uint64, func()) {
	path, err := collabSettingsPath()
	if err != nil {
		return 0, nil
	}
	s.collabSettingsMu.Lock()
	defer s.collabSettingsMu.Unlock()
	id, generation := s.dockAccountSnapshot()
	if id != owner || !core.ValidCollabChannelID(id) {
		return 0, nil
	}
	settings := s.collabSettingsCache.Load(path)
	view := s.syncViewerRosterSnapshotLocked(context.Background(), settings, false)
	if !view.Enabled || view.AccountGeneration != generation {
		return 0, nil
	}
	return s.collabViewerHub.WarmOpening(core.CollabViewerScope{Owner: owner, Generation: generation}, settings.Manual)
}

func (s *Server) handleViewerSelection(w http.ResponseWriter, r *http.Request) {
	s.handleNativeViewer(w, r, true)
}

func (s *Server) handleViewerStream(w http.ResponseWriter, r *http.Request) {
	s.handleNativeViewer(w, r, false)
}

func (s *Server) nativeCollabViewerAllowed(w http.ResponseWriter, r *http.Request) bool {
	cap, err := s.collabViewerNonce()
	if err != nil || cap == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(core.CollabViewerTokenHeader)), []byte(cap)) != 1 ||
		r.Host != "127.0.0.1:"+strconv.Itoa(s.Port()) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" ||
		r.Header.Get("Sec-Fetch-Mode") != "" || r.Header.Get("Sec-Fetch-Dest") != "" {
		http.Error(w, "native viewer required", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) handleNativeViewer(w http.ResponseWriter, r *http.Request, selection bool) {
	if !s.nativeCollabViewerAllowed(w, r) {
		return
	}
	q := r.URL.Query()
	g, err := strconv.ParseUint(q.Get("generation"), 10, 64)
	if err != nil || (!selection && !core.ValidCollabChannelID(q.Get("channel"))) || !core.ValidCollabChannelID(q.Get("owner")) {
		http.Error(w, "invalid subscription", http.StatusBadRequest)
		return
	}
	scope := core.CollabViewerScope{Owner: q.Get("owner"), Generation: g}
	if selection {
		s.collabViewerHub.ServeSelection(w, r, scope)
		return
	}
	s.collabViewerHub.ServeWindow(w, r, scope, q.Get("channel"))
}
