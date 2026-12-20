package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"sync"

	"chzzk-dock/core"
)

var collabViewerHub = core.NewCollabViewerHubWithPublicLookup(collabPublicRoomLookup)

func collabPublicRoomLookup(ctx context.Context, channel string, detail bool) (int, []byte, error) {
	if !core.ValidCollabChannelID(channel) {
		return http.StatusBadRequest, nil, nil
	}
	path := "/polling/v2/channels/" + channel + "/live-status"
	if detail {
		path = "/service/v3/channels/" + channel + "/live-detail"
	}
	return callChzzkCtx(ctx, http.MethodGet, path, nil, false)
}

var collabViewerNonce = sync.OnceValues(func() (string, error) {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(key[:]), nil
})

// Call with activeChannelIdLock held. Invalidate old streams immediately,
// including a sign-out/sign-in round trip ending on the same channel.
func advanceDockAccountRevisionLocked() {
	cachedAccountRevision++
	collabPartyCache.Lock()
	if collabPartyCache.cancelRefresh != nil {
		collabPartyCache.cancelRefresh()
		collabPartyCache.cancelRefresh = nil
	}
	collabPartyCache.Unlock()
	collabViewerHub.SetRoster(core.CollabViewerScope{Owner: cachedActiveChannelId, Generation: cachedAccountRevision}, core.PublicCollabView{})
}

// Called with collabSettingsMu held, so an older settings read cannot restore
// a removed channel after a newer read/save has taken effect.
func syncViewerRosterLocked(ctx context.Context, s *core.CollabSettings) core.PublicCollabView {
	return syncViewerRosterSnapshotLocked(ctx, s, true)
}

func syncViewerRosterSnapshotLocked(ctx context.Context, s *core.CollabSettings, refreshParty bool) core.PublicCollabView {
	id, g := dockAccountSnapshot()
	roster := publicRosterSnapshot(ctx, s.Auto, refreshParty)
	activeChannelIdLock.RLock()
	defer activeChannelIdLock.RUnlock()
	if cachedActiveChannelId != id || cachedAccountRevision != g || (roster.Own != nil && roster.Own.ID != id) {
		return core.PublicCollabView{}
	}
	view := cachedCollabView(s, roster)
	view.AccountGeneration, view.RosterNotice = g, roster.Notice
	collabViewerHub.SetRoster(core.CollabViewerScope{Owner: id, Generation: g}, view)
	return view
}

// Use the same full, authorized roster as the renderer. Opening a window early
// may start known sockets, but does not prefetch party membership or profiles.
func warmCollabViewerOpen(owner string) (uint64, func()) {
	path, err := collabSettingsPath()
	if err != nil {
		return 0, nil
	}
	collabSettingsMu.Lock()
	defer collabSettingsMu.Unlock()
	id, generation := dockAccountSnapshot()
	if id != owner || !core.ValidCollabChannelID(id) {
		return 0, nil
	}
	settings := collabSettingsCache.Load(path)
	view := syncViewerRosterSnapshotLocked(context.Background(), settings, false)
	if !view.Enabled || view.AccountGeneration != generation {
		return 0, nil
	}
	return collabViewerHub.WarmOpening(core.CollabViewerScope{Owner: owner, Generation: generation}, settings.Manual)
}

func handleViewerSelection(w http.ResponseWriter, r *http.Request) {
	handleNativeViewer(w, r, true)
}

func handleViewerStream(w http.ResponseWriter, r *http.Request) {
	handleNativeViewer(w, r, false)
}

func nativeCollabViewerAllowed(w http.ResponseWriter, r *http.Request) bool {
	cap, err := collabViewerNonce()
	if err != nil || cap == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(core.CollabViewerTokenHeader)), []byte(cap)) != 1 ||
		r.Host != "127.0.0.1:"+strconv.Itoa(activeHttpPort) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" ||
		r.Header.Get("Sec-Fetch-Mode") != "" || r.Header.Get("Sec-Fetch-Dest") != "" {
		http.Error(w, "native viewer required", http.StatusForbidden)
		return false
	}
	return true
}

func handleNativeViewer(w http.ResponseWriter, r *http.Request, selection bool) {
	if !nativeCollabViewerAllowed(w, r) {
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
		collabViewerHub.ServeSelection(w, r, scope)
		return
	}
	collabViewerHub.ServeWindow(w, r, scope, q.Get("channel"))
}
