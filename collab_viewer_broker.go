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

var collabViewerHub = core.NewCollabViewerHub()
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
	collabViewerHub.SetRoster(core.CollabViewerScope{Owner: cachedActiveChannelId, Generation: cachedAccountRevision}, core.PublicCollabView{})
}

// Called with collabSettingsMu held, so an older settings read cannot restore
// a removed channel after a newer read/save has taken effect.
func syncViewerRosterLocked(ctx context.Context, s *core.CollabSettings) core.PublicCollabView {
	id, g := dockAccountSnapshot()
	roster := publicRoster(ctx, s.Auto)
	activeChannelIdLock.RLock()
	defer activeChannelIdLock.RUnlock()
	if cachedActiveChannelId != id || cachedAccountRevision != g || (roster.Own != nil && roster.Own.ID != id) {
		return core.PublicCollabView{}
	}
	view := cachedCollabView(s, roster)
	view.AccountGeneration = g
	collabViewerHub.SetRoster(core.CollabViewerScope{Owner: id, Generation: g}, view)
	return view
}

func handleViewerStream(w http.ResponseWriter, r *http.Request) {
	cap, err := collabViewerNonce()
	if err != nil || cap == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get(core.CollabViewerTokenHeader)), []byte(cap)) != 1 ||
		r.Host != "127.0.0.1:"+strconv.Itoa(activeHttpPort) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" ||
		r.Header.Get("Sec-Fetch-Mode") != "" || r.Header.Get("Sec-Fetch-Dest") != "" {
		http.Error(w, "native viewer required", http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	g, err := strconv.ParseUint(q.Get("generation"), 10, 64)
	if err != nil || !core.ValidCollabChannelID(q.Get("channel")) || !core.ValidCollabChannelID(q.Get("owner")) {
		http.Error(w, "invalid subscription", http.StatusBadRequest)
		return
	}
	collabViewerHub.ServeWindow(w, r, core.CollabViewerScope{Owner: q.Get("owner"), Generation: g}, q.Get("channel"))
}
