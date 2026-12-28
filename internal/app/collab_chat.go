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
	"time"

	"chzzk-dock/internal/core"
)

type collabPreview struct {
	appearance *core.CollabSettings
	base       *core.CollabSettings
	merged     *core.CollabSettings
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

func (s *Server) cachedCollabView(settings *core.CollabSettings, roster core.CollabRoster) core.PublicCollabView {
	if s.collabViewCache.settings != settings || !collabPublicRosterEqual(s.collabViewCache.roster, roster, settings.Auto) {
		s.collabViewCache.settings = settings
		s.collabViewCache.view = core.MakePublicCollabView(*settings, roster)
	}
	s.collabViewCache.roster = roster
	return s.collabViewCache.view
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

func (s *Server) handleCollabChatWebview(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") != "window" {
		respondErr(w, http.StatusBadRequest, "합방 채팅 오버레이는 오버레이 소스에서 켜 주세요.")
		return
	}
	_, failure := s.runToolWindow(r.Context(), core.CollabChatReaderWindow, false, func() string {
		cid := s.resolveActiveChannelId()
		if !core.ValidCollabChannelID(cid) {
			return "login_required"
		}
		if err := s.startToolWebviewWithCollabWarm("--collab-chat-window", strconv.Itoa(s.Port()), cid, "window", cid); err != nil {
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

func (s *Server) collabProfile(ctx context.Context, id string) *core.CollabChannel {
	ctx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	code, data, err := s.callChzzkCtx(ctx, http.MethodGet, "/service/v1/channels/"+id, nil, false)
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

func (s *Server) collabPublicSearch(ctx context.Context, query string) ([]core.CollabChannel, bool) {
	ctx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	params := url.Values{"keyword": {query}, "size": {"5"}}
	code, data, err := s.callChzzkCtx(ctx, http.MethodGet, "/service/v1/search/channels?"+params.Encode(), nil, false)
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

func (s *Server) getCollabRoster(ctx context.Context) core.CollabRoster {
	out := core.CollabRoster{Party: []core.CollabChannel{}}
	cid, rev := s.dockAccountSnapshot()
	if !core.ValidCollabChannelID(cid) {
		return out
	}
	out.Own = s.collabProfile(ctx, cid)
	if out.Own == nil {
		out.Own = &core.CollabChannel{ID: cid, Name: "내 채널"}
	}
	if party, known := s.readCollabParty(ctx, cid); known {
		out.Party, out.PartyKnown, out.PartyKey = party.members, true, party.key
	}
	if active, revision := s.dockAccountSnapshot(); active != cid || revision != rev {
		return core.CollabRoster{Party: []core.CollabChannel{}}
	}
	return out
}

// Keep the existing credential and account revision checks on the party API.
type collabPartySnapshot struct {
	members []core.CollabChannel
	key     string
}

func (s *Server) readCollabParty(ctx context.Context, cid string) (collabPartySnapshot, bool) {
	req, current := s.partySession(cid)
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

func (s *Server) handleCollabChatRoster(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		settings, ok := core.DecodeCollabSettings(http.MaxBytesReader(w, r.Body, core.CollabSettingsMaxBytes))
		if !ok {
			respondErr(w, 400, "채널 설정을 확인해 주세요.")
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		plan := core.PlanCollabChannels(settings, s.publicRoster(r.Context(), true))
		respondOK(w, plan.PartyPage(page))
		return
	}
	respondOK(w, s.publicRoster(r.Context(), true))
}

func (s *Server) handleCollabChatSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(query) == 0 || len(query) > 768 {
		respondErr(w, http.StatusBadRequest, "채널명, 링크 또는 채널 ID를 입력해 주세요.")
		return
	}
	id := core.CollabQueryID(query)
	matches := []core.CollabChannel{}
	switch {
	case id != "":
		if c := s.collabProfile(r.Context(), id); c != nil {
			matches = append(matches, *c)
		}
	case !strings.ContainsAny(query, "/:"):
		if found, ok := s.collabPublicSearch(r.Context(), query); ok {
			respondOK(w, map[string]any{"channels": found})
			return
		}
		roster := s.getCollabRoster(r.Context())
		searchable := append([]core.CollabChannel{}, roster.Party...)
		if roster.Own != nil {
			searchable = append([]core.CollabChannel{*roster.Own}, searchable...)
		}
		for _, c := range searchable {
			if strings.Contains(strings.ToLower(c.Name), strings.ToLower(query)) {
				if c.Followers == nil {
					if found := s.collabProfile(r.Context(), c.ID); found != nil {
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

func (s *Server) publicRoster(ctx context.Context, needParty bool) core.CollabRoster {
	return s.publicRosterSnapshot(ctx, needParty, true)
}

func (s *Server) publicRosterSnapshot(ctx context.Context, needParty, refreshParty bool) core.CollabRoster {
	s.activeChannelIDLock.RLock()
	defer s.activeChannelIDLock.RUnlock()
	id, rev := s.cachedActiveChannelID, s.cachedAccountRevision
	if !core.ValidCollabChannelID(id) {
		return core.CollabRoster{}
	}
	if !needParty {
		return core.CollabRoster{Own: &core.CollabChannel{ID: id, Name: "내 채널"}, Notice: s.currentCollabRosterNotice()}
	}
	cache := &s.collabPartyCache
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
		go s.refreshPublicCollabRoster(refreshCtx, cancel, id, rev)
	}
	view := cache.good
	view.Notice, _ = s.collabRosterNotices.snapshot()
	cache.Unlock()
	return view
}

func (s *Server) refreshPublicCollabRoster(ctx context.Context, cancel context.CancelFunc, id string, rev uint64) {
	defer cancel()
	profile := loadPublicCollabParts(ctx, id, s.collabProfile, s.readCollabParty, func(party collabPartySnapshot) {
		s.publishCollabParty(id, rev, party)
	})
	s.activeChannelIDLock.RLock()
	defer s.activeChannelIDLock.RUnlock()
	cache := &s.collabPartyCache
	cache.Lock()
	defer cache.Unlock()
	if cache.id != id || cache.rev != rev {
		return
	}
	cache.refreshing, cache.cancelRefresh = false, nil
	cache.until = time.Now().Add(6 * time.Second)
	if s.cachedActiveChannelID != id || s.cachedAccountRevision != rev {
		return
	}
	if profile != nil && profile.ID == id {
		cache.good.Own = profile
	}
}

func (s *Server) handlePublicCollabView(w http.ResponseWriter, r *http.Request) {
	path, err := collabSettingsPath()
	if err != nil {
		respondOK(w, core.PublicCollabView{})
		return
	}
	s.collabSettingsMu.Lock()
	snapshot := s.collabSettingsCache.Load(path)
	if r.Method == http.MethodGet && s.collabPreviewSettings != nil {
		preview := s.collabPreviewSettings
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
			s.collabSettingsMu.Unlock()
			respondErr(w, 400, "표시 모드를 확인해 주세요.")
			return
		}
		if changed {
			err = core.SaveCollabSettings(path, settings)
			s.collabSettingsCache = core.CollabSettingsSnapshotCache{}
			snapshot = &settings
		}
	}
	if err != nil {
		s.collabSettingsMu.Unlock()
		respondErr(w, 500, "표시 모드를 저장하지 못했어요.")
		return
	}
	view := s.syncViewerRosterLocked(r.Context(), snapshot)
	s.collabSettingsMu.Unlock()
	w.Header().Set(core.CollabRosterNoticeHeader, strconv.FormatUint(view.RosterNotice, 10))
	respondOK(w, view)
}

func (s *Server) handleCollabChatSettings(w http.ResponseWriter, r *http.Request) {
	path, err := collabSettingsPath()
	if err != nil {
		respondErr(w, 500, "설정을 저장할 위치를 찾지 못했어요.")
		return
	}
	if r.Method == http.MethodGet {
		s.collabSettingsMu.Lock()
		settings := core.LoadCollabSettings(path)
		s.collabSettingsMu.Unlock()
		respondOK(w, settings)
		return
	}
	settings, ok := core.DecodeCollabSettings(http.MaxBytesReader(w, r.Body, core.CollabSettingsMaxBytes))
	if !ok {
		respondErr(w, 400, "합방 채팅 설정을 확인해 주세요.")
		return
	}
	s.collabSettingsMu.Lock()
	err = core.SaveCollabSettings(path, settings)
	s.collabSettingsCache = core.CollabSettingsSnapshotCache{}
	if err == nil {
		s.collabPreviewSettings = nil
		s.syncViewerRosterLocked(r.Context(), s.collabSettingsCache.Load(path))
	}
	s.collabSettingsMu.Unlock()
	if err != nil {
		respondErr(w, 500, "합방 채팅 설정을 저장하지 못했어요.")
		return
	}
	s.collabRosterNotices.publish()
	respondOK(w, settings)
}

// Only the persisted roster may drive subscriptions, even during an appearance preview.
func collabAppearance(saved, preview *core.CollabSettings) *core.CollabSettings {
	result := *preview
	result.Manual, result.Auto, result.Exclusion, result.Enabled = saved.Manual, saved.Auto, saved.Exclusion, saved.Enabled
	return &result
}

func (s *Server) handleCollabChatPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		s.collabSettingsMu.Lock()
		hadPreview := s.collabPreviewSettings != nil
		s.collabPreviewSettings = nil
		s.collabSettingsMu.Unlock()
		if hadPreview {
			s.collabRosterNotices.publish()
		}
		respondOK(w, map[string]any{"code": 200})
		return
	}
	settings, ok := core.DecodeCollabSettings(http.MaxBytesReader(w, r.Body, core.CollabSettingsMaxBytes))
	if !ok {
		respondErr(w, 400, "합방 채팅 설정을 확인해 주세요.")
		return
	}
	s.collabSettingsMu.Lock()
	s.collabPreviewSettings = &collabPreview{appearance: &settings}
	s.collabSettingsMu.Unlock()
	s.collabRosterNotices.publish()
	respondOK(w, map[string]any{"code": 200})
}
