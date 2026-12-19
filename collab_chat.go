package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"chzzk-dock/core"
)

var collabSettingsMu sync.Mutex
var collabSettingsCache core.CollabSettingsSnapshotCache

// Only access while holding collabSettingsMu. publicRoster publishes immutable
// slices; compare just the own/party fields which can affect the public view.
var collabViewCache struct {
	settings *core.CollabSettings
	roster   core.CollabRoster
	view     core.PublicCollabView
}

func collabPublicRosterEqual(a, b core.CollabRoster, auto bool) bool {
	if a.Own == nil || b.Own == nil {
		return a.Own == nil && b.Own == nil
	}
	if a.Own.ID != b.Own.ID || a.Own.Name != b.Own.Name {
		return false
	}
	if !auto {
		return true
	}
	if len(a.Party) != len(b.Party) {
		return false
	}
	if len(a.Party) == 0 || &a.Party[0] == &b.Party[0] {
		return true
	}
	for i, c := range a.Party {
		if c.ID != b.Party[i].ID || c.Name != b.Party[i].Name {
			return false
		}
	}
	return true
}

func cachedCollabView(s *core.CollabSettings, roster core.CollabRoster) core.PublicCollabView {
	if collabViewCache.settings != s || !collabPublicRosterEqual(collabViewCache.roster, roster, s.Auto) {
		collabViewCache.settings = s
		collabViewCache.view = core.MakePublicCollabView(*s, roster)
	}
	collabViewCache.roster = roster
	return collabViewCache.view
}

func collabSettingsPath() (string, error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "ChzzkObsDock", "collab-chat-settings.json"), nil
}

func collabChatLocal(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(peer)
		origin := r.Header.Get("Origin")
		if err != nil || ip == nil || !ip.IsLoopback() ||
			(origin != "" && origin != "http://"+r.Host) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			respondErr(w, http.StatusForbidden, "이 기능은 같은 컴퓨터에서만 쓸 수 있어요.")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next(w, r)
	}
}

func handleCollabChatWebview(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") != "window" {
		respondErr(w, http.StatusBadRequest, "합방 채팅 오버레이는 오버레이 소스에서 켜 주세요.")
		return
	}
	_, failure := runToolWindow(r.Context(), core.CollabChatReaderWindow, false, func() string {
		cid := resolveActiveChannelId()
		if !core.ValidCollabChannelID(cid) {
			return "login_required"
		}
		if err := startToolWebview("--collab-chat-window", strconv.Itoa(activeHttpPort), "window", cid); err != nil {
			core.LogError("[Collab Chat] Could not start window: %v", err)
			return "unavailable"
		}
		return ""
	})
	if failure != "" {
		toolWindowError(w, failure)
		return
	}
	respondOK(w, map[string]any{"message": "합방 채팅을 열었어요."})
}

type collabChannelInfo struct {
	ID        string `json:"channelId"`
	Name      string `json:"channelName"`
	Avatar    string `json:"channelImageUrl"`
	Followers *int   `json:"followerCount"`
}

func (c collabChannelInfo) channel() core.CollabChannel {
	return core.CollabChannel{ID: c.ID, Name: c.Name, Avatar: core.CollabAvatar(c.Avatar), Followers: c.Followers}
}

func collabProfile(ctx context.Context, id string) *core.CollabChannel {
	ctx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	code, data, err := callChzzkCtx(ctx, http.MethodGet, "/service/v1/channels/"+id, nil, false)
	var response struct {
		Content *collabChannelInfo `json:"content"`
	}
	if err != nil || code != http.StatusOK || json.Unmarshal(data, &response) != nil ||
		response.Content == nil || response.Content.ID != id || response.Content.Name == "" {
		return nil
	}
	c := response.Content.channel()
	return &c
}

func collabPublicSearch(ctx context.Context, query string) ([]core.CollabChannel, bool) {
	ctx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	params := url.Values{"keyword": {query}, "size": {"5"}}
	code, data, err := callChzzkCtx(ctx, http.MethodGet, "/service/v1/search/channels?"+params.Encode(), nil, false)
	var body struct {
		Code    int
		Content *struct {
			Data []struct {
				Channel collabChannelInfo
			}
		}
	}
	if err != nil || code != http.StatusOK || json.Unmarshal(data, &body) != nil || body.Code != http.StatusOK || body.Content == nil {
		return nil, false
	}
	out := []core.CollabChannel{}
	seen := map[string]bool{}
	for _, item := range body.Content.Data {
		c := item.Channel
		if !core.ValidCollabChannelID(c.ID) || c.Name == "" || seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		out = append(out, c.channel())
		if len(out) >= 5 {
			break
		}
	}
	return out, true
}

func getCollabRoster(ctx context.Context) core.CollabRoster {
	out := core.CollabRoster{Party: []core.CollabChannel{}}
	cid, rev := dockAccountSnapshot()
	if !core.ValidCollabChannelID(cid) {
		return out
	}
	out.Own = collabProfile(ctx, cid)
	if out.Own == nil {
		out.Own = &core.CollabChannel{ID: cid, Name: "내 채널"}
	}
	req, current := partySession(cid)
	if current() {
		ctx, stop := context.WithTimeout(ctx, 4*time.Second)
		defer stop()
		p := readParty(ctx, func(ctx context.Context, method, path string) (int, []byte, error) {
			return req(ctx, method, path, nil, "")
		}, "/manage/v1/channels/"+cid+"/party")
		if current() && p != nil && p.Code == http.StatusOK && (!p.Content.Participating || p.Content.Info != nil) {
			out.PartyKnown = true
			if p.Content.Participating {
				out.Party = core.CollectCollabPartyMembers(cid, p.Members(cid))
			}
		}
	}
	if active, revision := dockAccountSnapshot(); active != cid || revision != rev {
		return core.CollabRoster{Party: []core.CollabChannel{}}
	}
	return out
}

func handleCollabChatRoster(w http.ResponseWriter, r *http.Request) {
	respondOK(w, publicRoster(r.Context(), true))
}

func handleCollabChatSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(query) == 0 || len(query) > 768 {
		respondErr(w, http.StatusBadRequest, "채널명, 링크 또는 채널 ID를 입력해 주세요.")
		return
	}
	id := core.CollabQueryID(query)
	matches := []core.CollabChannel{}
	switch {
	case id != "":
		if c := collabProfile(r.Context(), id); c != nil {
			matches = append(matches, *c)
		}
	case !strings.ContainsAny(query, "/:"):
		if found, ok := collabPublicSearch(r.Context(), query); ok {
			respondOK(w, map[string]any{"channels": found})
			return
		}
		roster := getCollabRoster(r.Context())
		searchable := append([]core.CollabChannel{}, roster.Party...)
		if roster.Own != nil {
			searchable = append([]core.CollabChannel{*roster.Own}, searchable...)
		}
		for _, c := range searchable {
			if strings.Contains(strings.ToLower(c.Name), strings.ToLower(query)) {
				if c.Followers == nil {
					if found := collabProfile(r.Context(), c.ID); found != nil {
						c = *found
					}
				}
				matches = append(matches, c)
			}
			if len(matches) >= 5 {
				break
			}
		}
	}
	respondOK(w, map[string]any{"channels": matches})
}

var collabPartyCache struct {
	sync.Mutex
	id         string
	rev        uint64
	until      time.Time
	good       core.CollabRoster
	refreshing bool
}

func publicRoster(ctx context.Context, needParty bool) core.CollabRoster {
	id, rev := dockAccountSnapshot()
	if !core.ValidCollabChannelID(id) {
		return core.CollabRoster{}
	}
	if !needParty {
		return core.CollabRoster{Own: &core.CollabChannel{ID: id, Name: "내 채널"}}
	}
	cache := &collabPartyCache
	cache.Lock()
	if cache.id != id || cache.rev != rev {
		cache.id, cache.rev = id, rev
		cache.until = time.Time{}
		cache.refreshing = false
		cache.good = core.CollabRoster{Own: &core.CollabChannel{ID: id, Name: "내 채널"}}
	}
	if !cache.refreshing && !time.Now().Before(cache.until) {
		cache.refreshing = true
		go refreshPublicCollabRoster(ctx, id, rev)
	}
	view := cache.good
	cache.Unlock()
	if live, revision := dockAccountSnapshot(); live != id || revision != rev {
		return core.CollabRoster{}
	}
	return view
}

func refreshPublicCollabRoster(parent context.Context, id string, rev uint64) {
	// Keep the localhost settings/appearance response quick even during a slow upstream request.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 9*time.Second)
	defer cancel()
	roster := getCollabRoster(ctx)
	cache := &collabPartyCache
	cache.Lock()
	defer cache.Unlock()
	if cache.id != id || cache.rev != rev {
		return
	}
	cache.refreshing = false
	cache.until = time.Now().Add(6 * time.Second)
	if live, revision := dockAccountSnapshot(); live != id || revision != rev {
		return
	}
	if roster.Own != nil && roster.Own.ID == id {
		cache.good.Own = roster.Own
	}
	if roster.PartyKnown {
		cache.good.Party = roster.Party
		cache.good.PartyKnown = true
	}
}

func handlePublicCollabView(w http.ResponseWriter, r *http.Request) {
	path, err := collabSettingsPath()
	if err != nil {
		respondOK(w, core.PublicCollabView{})
		return
	}
	collabSettingsMu.Lock()
	snapshot := collabSettingsCache.Load(path)
	settings := *snapshot // scalars may change below; cached maps and slices stay immutable
	if r.Method == http.MethodPut {
		layout := r.URL.Query().Get("layout")
		if !core.ValidCollabLayout(layout) {
			collabSettingsMu.Unlock()
			respondErr(w, 400, "표시 모드를 확인해 주세요.")
			return
		}
		if settings.Layout != layout {
			settings.Layout = layout
			err = core.SaveCollabSettings(path, settings)
			collabSettingsCache = core.CollabSettingsSnapshotCache{}
			snapshot = &settings
		}
	}
	if err != nil {
		collabSettingsMu.Unlock()
		respondErr(w, 500, "표시 모드를 저장하지 못했어요.")
		return
	}
	view := syncViewerRosterLocked(r.Context(), snapshot)
	collabSettingsMu.Unlock()
	respondOK(w, view)
}

func handleCollabChatSettings(w http.ResponseWriter, r *http.Request) {
	path, err := collabSettingsPath()
	if err != nil {
		respondErr(w, 500, "설정을 저장할 위치를 찾지 못했어요.")
		return
	}
	if r.Method == http.MethodGet {
		collabSettingsMu.Lock()
		settings := core.LoadCollabSettings(path)
		collabSettingsMu.Unlock()
		respondOK(w, settings)
		return
	}
	settings, ok := core.DecodeCollabSettings(http.MaxBytesReader(w, r.Body, core.CollabSettingsMaxBytes))
	if !ok {
		respondErr(w, 400, "합방 채팅 설정을 확인해 주세요.")
		return
	}
	collabSettingsMu.Lock()
	err = core.SaveCollabSettings(path, settings)
	collabSettingsCache = core.CollabSettingsSnapshotCache{}
	if err == nil {
		syncViewerRosterLocked(r.Context(), collabSettingsCache.Load(path))
	}
	collabSettingsMu.Unlock()
	if err != nil {
		respondErr(w, 500, "합방 채팅 설정을 저장하지 못했어요.")
		return
	}
	respondOK(w, settings)
}
