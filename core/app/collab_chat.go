package app

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"chzzk-dock/core"
)

var collabSettingsMu sync.Mutex
var collabSettingsCache core.CollabSettingsSnapshotCache

type collabPreview struct {
	appearance *core.CollabSettings
	base       *core.CollabSettings
	merged     *core.CollabSettings
}

var collabPreviewSettings *collabPreview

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
	if a.PartyKey != b.PartyKey || len(a.Party) != len(b.Party) {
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
	dir, err := core.CollabDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "collab-chat-settings.json"), nil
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
		if err := startToolWebviewWithCollabWarm("--collab-chat-window", strconv.Itoa(activeHttpPort), cid, "window", cid); err != nil {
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
	if party, known := readCollabParty(ctx, cid); known {
		out.Party, out.PartyKnown, out.PartyKey = party.members, true, party.key
	}
	if active, revision := dockAccountSnapshot(); active != cid || revision != rev {
		return core.CollabRoster{Party: []core.CollabChannel{}}
	}
	return out
}

// Keep the existing credential and account revision checks on the party API.
type collabPartySnapshot struct {
	members []core.CollabChannel
	key     string
}

func readCollabParty(ctx context.Context, cid string) (collabPartySnapshot, bool) {
	req, current := partySession(cid)
	if !current() {
		return collabPartySnapshot{}, false
	}
	ctx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	p := readParty(ctx, func(ctx context.Context, method, path string) (int, []byte, error) {
		return req(ctx, method, path, nil, "")
	}, "/manage/v1/channels/"+cid+"/party")
	if ctx.Err() != nil || !current() || p == nil || p.Code != http.StatusOK {
		return collabPartySnapshot{}, false
	}
	if !p.Content.Participating {
		return collabPartySnapshot{members: []core.CollabChannel{}}, true
	}
	if p.Content.Info == nil {
		return collabPartySnapshot{}, false
	}
	return collabPartySnapshot{core.CollectCollabPartyMembers(cid, p.Members(cid)), cid + ":" + strconv.FormatInt(p.Content.Info.PartyNo, 10)}, true
}

// The channel ID is already known. Profile decoration must not delay when
// newly learned party channels can connect, regardless of completion order.
func loadPublicCollabParts(ctx context.Context, id string, profile func(context.Context, string) *core.CollabChannel, party func(context.Context, string) (collabPartySnapshot, bool), publishParty func(collabPartySnapshot)) *core.CollabChannel {
	own := make(chan *core.CollabChannel, 1)
	go func() { own <- profile(ctx, id) }()
	if channels, known := party(ctx, id); known && ctx.Err() == nil {
		publishParty(channels)
	}
	select {
	case channel := <-own:
		return channel
	case <-ctx.Done():
		return nil
	}
}

func handleCollabChatRoster(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		settings, ok := core.DecodeCollabSettings(http.MaxBytesReader(w, r.Body, core.CollabSettingsMaxBytes))
		if !ok {
			respondErr(w, 400, "채널 설정을 확인해 주세요.")
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		plan := core.PlanCollabChannels(settings, publicRoster(r.Context(), true))
		respondOK(w, plan.PartyPage(page))
		return
	}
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
	id            string
	rev           uint64
	until         time.Time
	good          core.CollabRoster
	refreshing    bool
	cancelRefresh context.CancelFunc
}

func publicRoster(ctx context.Context, needParty bool) core.CollabRoster {
	return publicRosterSnapshot(ctx, needParty, true)
}

func publicRosterSnapshot(ctx context.Context, needParty, refreshParty bool) core.CollabRoster {
	activeChannelIdLock.RLock()
	defer activeChannelIdLock.RUnlock()
	id, rev := cachedActiveChannelId, cachedAccountRevision
	if !core.ValidCollabChannelID(id) {
		return core.CollabRoster{}
	}
	if !needParty {
		return core.CollabRoster{Own: &core.CollabChannel{ID: id, Name: "내 채널"}, Notice: currentCollabRosterNotice()}
	}
	cache := &collabPartyCache
	cache.Lock()
	if cache.id != id || cache.rev != rev {
		cache.id, cache.rev = id, rev
		cache.until = time.Time{}
		cache.refreshing = false
		if cache.cancelRefresh != nil {
			cache.cancelRefresh()
			cache.cancelRefresh = nil
		}
		cache.good = core.CollabRoster{Own: &core.CollabChannel{ID: id, Name: "내 채널"}}
	}
	if refreshParty && !cache.refreshing && !time.Now().Before(cache.until) {
		// Outlive the immediate snapshot request, but stop on an account switch.
		refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 9*time.Second)
		cache.refreshing, cache.cancelRefresh = true, cancel
		go refreshPublicCollabRoster(refreshCtx, cancel, id, rev)
	}
	view := cache.good
	view.Notice, _ = collabRosterNotices.snapshot()
	cache.Unlock()
	return view
}

func refreshPublicCollabRoster(ctx context.Context, cancel context.CancelFunc, id string, rev uint64) {
	defer cancel()
	profile := loadPublicCollabParts(ctx, id, collabProfile, readCollabParty, func(party collabPartySnapshot) {
		publishCollabParty(id, rev, party)
	})
	activeChannelIdLock.RLock()
	defer activeChannelIdLock.RUnlock()
	cache := &collabPartyCache
	cache.Lock()
	defer cache.Unlock()
	if cache.id != id || cache.rev != rev {
		return
	}
	cache.refreshing, cache.cancelRefresh = false, nil
	cache.until = time.Now().Add(6 * time.Second)
	if cachedActiveChannelId != id || cachedAccountRevision != rev {
		return
	}
	if profile != nil && profile.ID == id {
		cache.good.Own = profile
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
	if r.Method == http.MethodGet && collabPreviewSettings != nil {
		preview := collabPreviewSettings
		if preview.base != snapshot {
			preview.base = snapshot
			preview.merged = collabAppearance(snapshot, preview.appearance)
		}
		snapshot = preview.merged
	}
	settings := *snapshot // scalars may change below; cached maps and slices stay immutable
	if r.Method == http.MethodPut {
		query := r.URL.Query()
		layout, badges := query.Get("layout"), query.Get("showBadges")
		changed := false
		switch {
		case len(query) == 1 && core.ValidCollabLayout(layout):
			changed, settings.Layout = settings.Layout != layout, layout
		case len(query) == 1 && (badges == "true" || badges == "false"):
			show := badges == "true"
			changed, settings.ShowBadges = settings.ShowBadges != show, show
		default:
			collabSettingsMu.Unlock()
			respondErr(w, 400, "표시 모드를 확인해 주세요.")
			return
		}
		if changed {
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
	w.Header().Set(core.CollabRosterNoticeHeader, strconv.FormatUint(view.RosterNotice, 10))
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
		collabPreviewSettings = nil
		syncViewerRosterLocked(r.Context(), collabSettingsCache.Load(path))
	}
	collabSettingsMu.Unlock()
	if err != nil {
		respondErr(w, 500, "합방 채팅 설정을 저장하지 못했어요.")
		return
	}
	collabRosterNotices.publish()
	respondOK(w, settings)
}

// Only the persisted roster may drive subscriptions, even during an appearance preview.
func collabAppearance(saved, preview *core.CollabSettings) *core.CollabSettings {
	result := *preview
	result.Manual, result.Auto, result.Exclusion, result.Enabled = saved.Manual, saved.Auto, saved.Exclusion, saved.Enabled
	return &result
}

func handleCollabChatPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		collabSettingsMu.Lock()
		hadPreview := collabPreviewSettings != nil
		collabPreviewSettings = nil
		collabSettingsMu.Unlock()
		if hadPreview {
			collabRosterNotices.publish()
		}
		respondOK(w, map[string]any{"code": 200})
		return
	}
	settings, ok := core.DecodeCollabSettings(http.MaxBytesReader(w, r.Body, core.CollabSettingsMaxBytes))
	if !ok {
		respondErr(w, 400, "합방 채팅 설정을 확인해 주세요.")
		return
	}
	collabSettingsMu.Lock()
	collabPreviewSettings = &collabPreview{appearance: &settings}
	collabSettingsMu.Unlock()
	collabRosterNotices.publish()
	respondOK(w, map[string]any{"code": 200})
}
