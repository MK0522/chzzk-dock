package app

import (
	"chzzk-dock/internal/streamdeck"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"chzzk-dock/internal/core"
)

func (s *Server) enableDeckBridge() {
	controller := &deckController{srv: s}
	b, err := streamdeck.OpenDeckBridge(s.Port(), controller.run)
	if err != nil {
		core.LogWarn("[Stream Deck] 로컬 연결을 준비하지 못했습니다.")
		return
	}
	s.deckBridge = b
}

func (s *Server) deckBroadcastStatus(ctx context.Context, channel string) *bool {
	live, err := s.fetchLiveStatusWithCtx(ctx, channel)
	if err != nil || live == nil {
		return nil
	}
	status := strings.ToUpper(strings.TrimSpace(live.Status))
	switch status {
	case "OPEN", "CLOSE", "CLOSED":
		onAir := status == "OPEN"
		return &onAir
	}
	return nil
}

type deckAdCache struct {
	channel     string
	revision    uint64
	isLive      *bool
	canPostpone *bool
	remained    *int
}

type deckController struct {
	srv          *Server
	command      sync.Mutex
	profiles     deckProfileCache
	liveMu       sync.Mutex
	live         *streamdeck.DeckLive
	liveRevision uint64
	adMu         sync.Mutex
	ad           deckAdCache
}

func (d *deckController) storeAd(cid string, revision uint64, st *AdTimelineState) {
	d.adMu.Lock()
	defer d.adMu.Unlock()
	if st == nil {
		d.ad = deckAdCache{channel: cid, revision: revision}
		return
	}
	isLive := st.IsLive
	can := st.CanPostpone()
	var remained *int
	if st.RemainedPostponeCount != nil {
		v := *st.RemainedPostponeCount
		remained = &v
	}
	d.ad = deckAdCache{channel: cid, revision: revision, isLive: &isLive, canPostpone: &can, remained: remained}
}

func (d *deckController) adSnapshot(cid string, revision uint64) deckAdCache {
	d.adMu.Lock()
	defer d.adMu.Unlock()
	if cid == "" || d.ad.channel != cid || d.ad.revision != revision {
		d.ad = deckAdCache{}
		return deckAdCache{}
	}
	out := deckAdCache{channel: d.ad.channel, revision: d.ad.revision}
	if d.ad.isLive != nil {
		v := *d.ad.isLive
		out.isLive = &v
	}
	if d.ad.canPostpone != nil {
		v := *d.ad.canPostpone
		out.canPostpone = &v
	}
	if d.ad.remained != nil {
		v := *d.ad.remained
		out.remained = &v
	}
	return out
}

func (d *deckController) refreshAd(ctx context.Context, cid string, revision uint64) {
	adCtx, adCancel := context.WithTimeout(ctx, 4*time.Second)
	defer adCancel()
	if st, _, err := d.srv.fetchAdTimelineState(adCtx, cid); err == nil && st != nil {
		d.storeAd(cid, revision, st)
	}
}

func (d *deckController) liveState(revision uint64) *streamdeck.DeckLive {
	d.liveMu.Lock()
	defer d.liveMu.Unlock()
	if d.live != nil && revision < d.liveRevision {
		return &streamdeck.DeckLive{FetchLive: d.srv.deckBroadcastStatus}
	}
	if d.live == nil || d.liveRevision != revision {
		d.liveRevision = revision
		d.live = &streamdeck.DeckLive{FetchLive: d.srv.deckBroadcastStatus}
	}
	return d.live
}

type deckLayer struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Running       bool    `json:"running"`
	Enabled       bool    `json:"enabled"`
	Excluded      bool    `json:"excludeFromCapture"`
	Applied       *bool   `json:"captureApplied"`
	ModeOverride  *uint32 `json:"modeOverride"`
	EffectiveMode uint32  `json:"effectiveMode"`
}

type deckSnapshot struct {
	OK               bool          `json:"ok"`
	Theme            string        `json:"theme"`
	ProfileID        string        `json:"profileId"`
	Profiles         []deckProfile `json:"profiles"`
	AccountRevision  string        `json:"accountRevision"`
	Error            string        `json:"error,omitempty"`
	ChannelID        string        `json:"channelId"`
	DockToggle       bool          `json:"dockToggle"`
	DockWindow       string        `json:"dockWindow"`
	DockTopmost      *bool         `json:"dockTopmost"`
	ChatWindow       string        `json:"chatWindow"`
	ChatTopmost      *bool         `json:"chatTopmost"`
	RemoteWindow     string        `json:"remoteWindow"`
	RemoteTopmost    *bool         `json:"remoteTopmost"`
	RemotePanel      *bool         `json:"remotePanel"`
	CollabWindow     string        `json:"collabWindow"`
	CollabTopmost    *bool         `json:"collabTopmost"`
	AdCanPostpone    *bool         `json:"adCanPostpone"`
	AdRemained       *int          `json:"adRemained"`
	Mode             uint32        `json:"mode"`
	CaptureSupported bool          `json:"captureSupported"`
	CaptureExcluded  bool          `json:"captureExcluded"`
	Layers           []deckLayer   `json:"layers"`
	streamdeck.DeckLiveState
}

func (d *deckController) run(ctx context.Context, c streamdeck.DeckCommand) any {
	s := d.srv
	switch c.Action {
	case "profile.switch":
		if !s.dockAccountMu.TryLock() {
			return deckSnapshot{Error: "busy"}
		}
		defer s.dockAccountMu.Unlock()
	default:
		if !s.dockAccountMu.TryRLock() {
			return deckSnapshot{Error: "busy"}
		}
		defer s.dockAccountMu.RUnlock()
	}
	cid, revision := s.dockAccountSnapshot()
	if !channelIdRegex.MatchString(cid) || s.dockLoginPending() {
		cid = ""
	}
	live := d.liveState(revision)
	failure := ""
	if c.Action != "state" {
		if d.command.TryLock() {
			defer d.command.Unlock()
		} else {
			failure = "busy"
		}
	}
	if failure == "" && deckAccountScoped(c.Action) && c.AccountRevision != strconv.FormatUint(revision, 10) {
		failure = "channel_changed"
	}
	if failure == "" {
		switch c.Action {
		case "profile.switch":
			failure = d.switchProfile(ctx, cid, c)
			if failure == "" {
				cid, revision = s.dockAccountSnapshot()
				live = d.liveState(revision)
			}
		case "theme.set":
			failure = s.setDeckTheme(c.ExpectedTheme, c.Theme)
		case "dock.open", "dock.toggle", "dock.pin":
			failure = deckMainWindow(ctx, c)
		case "chat.toggle", "remote.toggle", "collab.toggle":
			failure = s.deckWindow(ctx, c, cid)
		case "ad.postpone":
			failure = d.postponeAd(ctx, cid, revision)
		case "overlay.mode", "overlay.layer.mode", "overlay.toggle", "overlay.capture":
			failure = s.deckOverlay(ctx, c, cid)
		case "chat.emoji", "chat.slow", "remote.pause", "remote.skip", "state":
			if c.Action != "state" || cid != "" && (slices.Contains(c.Groups, "chat") || slices.Contains(c.Groups, "remote")) {
				ctx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
				defer cancel()
				request, current := s.partySession(cid)
				failure = live.Run(ctx, c, cid, request, current)
				if c.Action == "state" && failure == "busy" {
					failure = ""
				}
				if failure == "" {
					switch c.Action {
					case "chat.emoji", "chat.slow":
						state := live.Snapshot(cid)
						body, _ := json.Marshal(map[string]any{"channelId": cid, "emojiOnly": state.EmojiOnly, "slowSec": state.SlowSec})
						s.broadcastDockEvent("chat-mode", string(body))
					case "remote.pause":
						s.notifyRemoteChange(cid, "state")
					case "remote.skip":
						s.notifyRemoteChange(cid, "refresh")
					}
				}
			}
		default:
			failure = "invalid_action"
		}
	}
	var profiles []deckProfile
	if c.Action == "state" && cid != "" && slices.Contains(c.Groups, "profiles") {
		if entries := d.profiles.list(ctx, s, core.LoadConfig()); entries != nil {
			profiles = make([]deckProfile, 0, len(entries))
			for _, p := range entries {
				profiles = append(profiles, p.deckProfile)
			}
		}
	}
	if current, latest := s.dockAccountSnapshot(); latest != revision || cid != "" && cid != current {
		cid = ""
		profiles = nil
		revision = latest
		failure = "channel_changed"
	}
	state := deckSnapshot{
		ProfileID: deckProfileID(cid), Profiles: profiles, AccountRevision: strconv.FormatUint(revision, 10),
		Theme:     core.LoadSettings().GetThemeMode(),
		ChannelID: cid,
		Mode:      core.CurrentOverlayMode(), CaptureSupported: core.SupportsExcludeFromCapture(),
		Layers: []deckLayer{}, DeckLiveState: live.Snapshot(cid),
	}
	state.DockToggle = true
	state.DockWindow, state.DockTopmost = core.DeckMainWindow()
	state.ChatWindow, state.ChatTopmost = core.ChatWindow.DeckWindow()
	state.RemoteWindow, state.RemoteTopmost = core.CustomRemoteWindow.DeckWindow()
	state.CollabWindow, state.CollabTopmost = core.CollabChatReaderWindow.DeckWindow()
	state.RemotePanel, _ = core.DockRemoteState()
	if cid != "" && slices.Contains(c.Groups, "ad") {
		d.refreshAd(ctx, cid, revision)
	}
	if ad := d.adSnapshot(cid, revision); cid != "" {
		state.AdCanPostpone = ad.canPostpone
		state.AdRemained = ad.remained
		if state.IsLive == nil && ad.isLive != nil {
			state.IsLive = ad.isLive
		}
	}
	layers, err := core.LoadOverlayLayers()
	exclude, err2 := core.LoadOverlayCaptureExclude()
	state.CaptureExcluded = exclude
	if failure == "" && (err != nil || err2 != nil) {
		failure = "unknown_state"
	}
	for _, layer := range layers {
		state.Layers = append(state.Layers, deckLayer{ID: layer.ID, Name: layer.Name, Running: core.OverlayLayerOpen(layer.ID), Enabled: layer.Enabled, Excluded: layer.CaptureExcluded(), Applied: core.OverlayCaptureApplied(layer.ID), ModeOverride: layer.ModeOverride, EffectiveMode: layer.EffectiveMode(state.Mode)})
	}
	state.OK, state.Error = failure == "", failure
	return state
}

func deckAccountScoped(action string) bool {
	switch action {
	case "state", "theme.set", "dock.open", "dock.toggle", "dock.pin":
		return false
	}
	return true
}

func (d *deckController) postponeAd(ctx context.Context, cid string, revision uint64) string {
	s := d.srv
	if cid == "" {
		return "login_required"
	}
	if !s.adPostponeMu.TryLock() {
		return "busy"
	}
	defer s.adPostponeMu.Unlock()
	request, current := s.partySession(cid)
	if !current() {
		return "channel_changed"
	}
	ctx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer cancel()
	before, _, err := s.fetchAdTimelineState(ctx, cid)
	if !current() {
		return "channel_changed"
	}
	if err != nil {
		return "unavailable"
	}
	d.storeAd(cid, revision, before)
	if !before.CanPostpone() {
		if !before.IsLive {
			return "offline"
		}
		return "state_changed"
	}
	path := "/manage/v2/channels/" + cid + "/live-ad-schedule/postpone"
	status, data, err := core.RequestManagementJSON(ctx, request, "POST", path, nil)
	if !current() {
		return "channel_changed"
	}
	if err != nil || !core.ManagementActionOK(status, data) {
		return "unavailable"
	}
	after, _, err := s.fetchAdTimelineState(ctx, cid)
	if !current() {
		return "channel_changed"
	}
	if err == nil && after != nil {
		d.storeAd(cid, revision, after)
		s.adMonitor.NotifyExternalPostpone(after)
	}
	s.notifyRemoteChange(cid, "refresh")
	return ""
}

func deckMainWindow(ctx context.Context, c streamdeck.DeckCommand) string {
	if c.Action == "dock.pin" {
		if c.Enabled == nil {
			return "invalid_action"
		}
		want := *c.Enabled
		if failure := core.RequestDeckMainPin(want); failure != "" {
			return failure
		}
		return waitForTool(ctx, 2200*time.Millisecond, func() (bool, string) {
			state, pin := core.DeckMainWindow()
			if state == "closed" {
				return false, "window_closed"
			}
			return pin != nil && *pin == want, ""
		})
	}
	want, failure := core.RequestDeckMainWindow(c.Action == "dock.toggle")
	if failure != "" {
		return failure
	}
	return waitForTool(ctx, 6*time.Second, func() (bool, string) {
		if core.DockRemoteBlocked() {
			return false, "window_blocked"
		}
		state, _ := core.DeckMainWindow()
		return state == want, ""
	})
}

func deckWait(ctx context.Context, confirmed func() bool) string {
	return waitForTool(ctx, 2200*time.Millisecond, func() (bool, string) { return confirmed(), "" })
}

func waitForTool(ctx context.Context, timeout time.Duration, check func() (bool, string)) string {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	clock := time.NewTicker(60 * time.Millisecond)
	defer clock.Stop()
	for {
		if done, failure := check(); done || failure != "" {
			return failure
		}
		select {
		case <-ctx.Done():
			return "unconfirmed"
		case <-clock.C:
		}
	}
}

// Both the local dock buttons and Stream Deck wait for the native window,
// not for navigation or a network response from CHZZK.
func (s *Server) runToolWindow(ctx context.Context, tool core.ToolWindow, toggle bool, start func() string) (closed bool, failure string) {
	if !s.toolWindowCommand.TryLock() {
		return false, "busy"
	}
	defer s.toolWindowCommand.Unlock()
	return confirmToolWindow(ctx, tool.ShowOrToggleExisting(toggle), start, tool.State, tool.Blocked)
}

func confirmToolWindow(ctx context.Context, operation string, start, state func() string, blocked func() bool) (closed bool, failure string) {
	timeout := 2200 * time.Millisecond
	closed = operation == "closed"
	switch operation {
	case "absent":
		if failure = start(); failure != "" {
			return false, failure
		}
		timeout = 6 * time.Second
	case "restored", "closed":
	default:
		return false, operation
	}
	failure = waitForTool(ctx, timeout, func() (bool, string) {
		if blocked() {
			return false, "window_blocked"
		}
		if closed {
			return state() == "closed", ""
		}
		return state() == "foreground", ""
	})
	return closed, failure
}

func (s *Server) deckWindow(ctx context.Context, c streamdeck.DeckCommand, cid string) string {
	if c.Enabled != nil {
		tool := core.ChatWindow
		switch c.Action {
		case "remote.toggle":
			if !c.NewWindow {
				return "unsupported"
			}
			tool = core.CustomRemoteWindow
		case "collab.toggle":
			tool = core.CollabChatReaderWindow
		}
		if !s.toolWindowCommand.TryLock() {
			return "busy"
		}
		defer s.toolWindowCommand.Unlock()
		want := *c.Enabled
		hwnd, failure := tool.RequestDeckPin(want)
		if failure != "" {
			return failure
		}
		return waitForTool(ctx, 2200*time.Millisecond, func() (bool, string) {
			return tool.ConfirmDeckPin(hwnd, want)
		})
	}
	if c.Action == "remote.toggle" && !c.NewWindow {
		panel, fg := core.DockRemoteState()
		open := panel == nil || !*panel || !fg
		if open && cid == "" {
			return "login_required"
		}
		if core.DockRemoteBlocked() {
			return "window_blocked"
		}
		if !core.RequestDockRemote(open) {
			return "unavailable"
		}
		return waitForTool(ctx, 6*time.Second, func() (bool, string) {
			if core.DockRemoteBlocked() {
				return false, "window_blocked"
			}
			panel, fg := core.DockRemoteState()
			return panel != nil && *panel == open && (!open || fg), ""
		})
	}
	tool, mode, arg := core.ChatWindow, "--chat", cid
	if c.Action == "remote.toggle" {
		tool, mode, arg = core.CustomRemoteWindow, "--custom-remote", strconv.Itoa(s.Port())
	}
	if c.Action == "collab.toggle" {
		tool = core.CollabChatReaderWindow
		_, failure := s.runToolWindow(ctx, tool, true, func() string {
			if cid == "" {
				return "login_required"
			}
			if err := s.startToolWebviewWithCollabWarm("--collab-chat-window", strconv.Itoa(s.Port()), cid, "window", cid); err != nil {
				return "unavailable"
			}
			return ""
		})
		return failure
	}
	_, failure := s.runToolWindow(ctx, tool, true, func() string {
		if cid == "" {
			return "login_required"
		}
		if err := s.startToolWebview(mode, arg); err != nil {
			return "unavailable"
		}
		return ""
	})
	return failure
}
func (s *Server) deckOverlay(ctx context.Context, c streamdeck.DeckCommand, cid string) string {
	if c.Action == "overlay.mode" {
		if c.Mode == nil || *c.Mode > 2 {
			return "invalid_action"
		}
		if core.CurrentOverlayMode() == *c.Mode {
			return ""
		}
		if !core.RequestOverlayMode(*c.Mode) {
			return "unavailable"
		}
		return deckWait(ctx, func() bool { return core.CurrentOverlayMode() == *c.Mode })
	}
	if c.ID == "" {
		return "not_found"
	}
	if c.Action == "overlay.layer.mode" {
		if (c.Mode == nil) != c.FollowGlobal || (c.Mode != nil && *c.Mode > 2) {
			return "invalid_action"
		}
		s.overlayChanges.Lock()
		err := core.SetOverlayLayerMode(c.ID, c.Mode)
		s.overlayChanges.Unlock()
		switch {
		case errors.Is(err, os.ErrNotExist):
			return "not_found"
		case err != nil:
			return "unavailable"
		}
		return ""
	}
	if c.Action == "overlay.capture" && c.Enabled == nil {
		return "invalid_action"
	}
	s.overlayChanges.Lock()
	if c.Action == "overlay.capture" {
		next, err := core.SetOverlayLayerCapture(c.ID, *c.Enabled)
		s.overlayChanges.Unlock()
		switch {
		case errors.Is(err, core.ErrOverlayCaptureLocked):
			return "capture_locked"
		case errors.Is(err, os.ErrNotExist):
			return "not_found"
		case err != nil:
			return "unavailable"
		}
		return deckWait(ctx, func() bool {
			applied := core.OverlayCaptureApplied(c.ID)
			return !core.OverlayLayerOpen(c.ID) || (applied != nil && *applied == next)
		})
	}
	layers, err := core.LoadOverlayLayers()
	if err != nil {
		s.overlayChanges.Unlock()
		return "unknown_state"
	}
	for _, layer := range layers {
		if layer.ID != c.ID {
			continue
		}
		show := !layer.Enabled && !core.OverlayLayerOpen(layer.ID)
		channel := ""
		if show && layer.RequiresChatChannel() {
			if cid == "" {
				s.overlayChanges.Unlock()
				return "login_required"
			}
			channel = cid
		}
		err := s.changeOverlayVisibility(layer, show, channel)
		s.overlayChanges.Unlock()
		if err != nil {
			return "unavailable"
		}
		return deckWait(ctx, func() bool { return core.OverlayLayerOpen(c.ID) == show })
	}
	s.overlayChanges.Unlock()
	return "not_found"
}

func (s *Server) setDeckTheme(expected, theme string) string {
	if (expected != "dark" && expected != "light") || (theme != "dark" && theme != "light") || expected == theme {
		return "invalid_action"
	}
	s.dockSettingsPatchMu.Lock()
	defer s.dockSettingsPatchMu.Unlock()
	stateChanged := errors.New("theme state changed")
	st, err := core.UpdateSettings(func(st *core.AppSettings) error {
		if st.GetThemeMode() != expected {
			return stateChanged
		}
		st.SetThemeMode(theme)
		return nil
	})
	if errors.Is(err, stateChanged) {
		return "state_changed"
	}
	if err != nil || st.GetThemeMode() != theme {
		return "unconfirmed"
	}
	s.broadcastDockEvent("theme", theme)
	return ""
}
