package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"chzzk-dock/core"
)

var deckBridge *core.DeckBridge

func enableDeckBridge() {
	controller := &deckController{}
	b, err := core.OpenDeckBridge(activeHttpPort, controller.run)
	if err != nil {
		core.LogWarn("[Stream Deck] 로컬 연결을 준비하지 못했습니다.")
		return
	}
	deckBridge = b
}

func deckBroadcastStatus(ctx context.Context, channel string) *bool {
	live, err := fetchLiveStatusWithCtx(ctx, channel)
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
	command      sync.Mutex
	profiles     deckProfileCache
	liveMu       sync.Mutex
	live         *core.DeckLive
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
	if st, _, err := fetchAdTimelineState(adCtx, cid); err == nil && st != nil {
		d.storeAd(cid, revision, st)
	}
}

func (d *deckController) liveState(revision uint64) *core.DeckLive {
	d.liveMu.Lock()
	defer d.liveMu.Unlock()
	if d.live != nil && revision < d.liveRevision {
		return &core.DeckLive{FetchLive: deckBroadcastStatus}
	}
	if d.live == nil || d.liveRevision != revision {
		d.liveRevision = revision
		d.live = &core.DeckLive{FetchLive: deckBroadcastStatus}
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
	RemoteWindow       string        `json:"remoteWindow"`
	RemoteTopmost      *bool         `json:"remoteTopmost"`
	RemotePanel        *bool         `json:"remotePanel"`
	CollabWindow     string        `json:"collabWindow"`
	CollabTopmost    *bool         `json:"collabTopmost"`
	AdCanPostpone    *bool         `json:"adCanPostpone"`
	AdRemained       *int          `json:"adRemained"`
	Mode             uint32        `json:"mode"`
	CaptureSupported bool          `json:"captureSupported"`
	CaptureExcluded  bool          `json:"captureExcluded"`
	Layers           []deckLayer   `json:"layers"`
	core.DeckLiveState
}

func (d *deckController) run(ctx context.Context, c core.DeckCommand) any {
	switch c.Action {
	case "profile.switch":
		if !dockAccountMu.TryLock() {
			return deckSnapshot{Error: "busy"}
		}
		defer dockAccountMu.Unlock()
	default:
		if !dockAccountMu.TryRLock() {
			return deckSnapshot{Error: "busy"}
		}
		defer dockAccountMu.RUnlock()
	}
	cid, revision := dockAccountSnapshot()
	if !channelIdRegex.MatchString(cid) || dockLoginPending() {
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
				cid, revision = dockAccountSnapshot()
				live = d.liveState(revision)
			}
		case "theme.set":
			failure = setDeckTheme(c.ExpectedTheme, c.Theme)
		case "dock.open", "dock.toggle", "dock.pin":
			failure = deckMainWindow(ctx, c)
		case "chat.toggle", "remote.toggle", "collab.toggle":
			failure = deckWindow(ctx, c, cid)
		case "ad.postpone":
			failure = d.postponeAd(ctx, cid, revision)
		case "overlay.mode", "overlay.layer.mode", "overlay.toggle", "overlay.capture":
			failure = deckOverlay(ctx, c, cid)
		case "chat.emoji", "chat.slow", "remote.pause", "remote.skip", "state":
			if c.Action != "state" || cid != "" && (slices.Contains(c.Groups, "chat") || slices.Contains(c.Groups, "remote")) {
				ctx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
				defer cancel()
				request, current := partySession(cid)
				failure = live.Run(ctx, c, cid, request, current)
				if c.Action == "state" && failure == "busy" {
					failure = ""
				}
				if failure == "" {
					switch c.Action {
					case "chat.emoji", "chat.slow":
						state := live.Snapshot(cid)
						body, _ := json.Marshal(map[string]any{"channelId": cid, "emojiOnly": state.EmojiOnly, "slowSec": state.SlowSec})
						broadcastDockEvent("chat-mode", string(body))
					case "remote.pause":
						notifyRemoteChange(cid, "state")
					case "remote.skip":
						notifyRemoteChange(cid, "refresh")
					}
				}
			}
		default:
			failure = "invalid_action"
		}
	}
	var profiles []deckProfile
	if c.Action == "state" && cid != "" && slices.Contains(c.Groups, "profiles") {
		if entries := d.profiles.list(ctx, core.LoadConfig()); entries != nil {
			profiles = make([]deckProfile, 0, len(entries))
			for _, p := range entries {
				profiles = append(profiles, p.deckProfile)
			}
		}
	}
	if current, latest := dockAccountSnapshot(); latest != revision || cid != "" && cid != current {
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
	if cid == "" {
		return "login_required"
	}
	if !adPostponeMu.TryLock() {
		return "busy"
	}
	defer adPostponeMu.Unlock()
	request, current := partySession(cid)
	if !current() {
		return "channel_changed"
	}
	ctx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer cancel()
	before, _, err := fetchAdTimelineState(ctx, cid)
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
	if err != nil || status != 200 {
		return "unavailable"
	}
	if _, ok := core.ManagementContent(data); !ok {
		return "unavailable"
	}
	after, _, err := fetchAdTimelineState(ctx, cid)
	if !current() {
		return "channel_changed"
	}
	if err == nil && after != nil {
		d.storeAd(cid, revision, after)
		globalAdMonitor.NotifyExternalPostpone(after)
	}
	notifyRemoteChange(cid, "refresh")
	return ""
}

func deckMainWindow(ctx context.Context, c core.DeckCommand) string {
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

var toolWindowCommand sync.Mutex

// Both the local dock buttons and Stream Deck wait for the native window,
// not for navigation or a network response from CHZZK.
func runToolWindow(ctx context.Context, tool core.ToolWindow, toggle bool, start func() string) (closed bool, failure string) {
	if !toolWindowCommand.TryLock() {
		return false, "busy"
	}
	defer toolWindowCommand.Unlock()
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

func deckWindow(ctx context.Context, c core.DeckCommand, cid string) string {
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
		if !toolWindowCommand.TryLock() {
			return "busy"
		}
		defer toolWindowCommand.Unlock()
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
		tool, mode, arg = core.CustomRemoteWindow, "--custom-remote", strconv.Itoa(activeHttpPort)
	}
	if c.Action == "collab.toggle" {
		tool = core.CollabChatReaderWindow
		_, failure := runToolWindow(ctx, tool, true, func() string {
			if cid == "" {
				return "login_required"
			}
			if err := startToolWebviewWithCollabWarm("--collab-chat-window", strconv.Itoa(activeHttpPort), cid, "window", cid); err != nil {
				return "unavailable"
			}
			return ""
		})
		return failure
	}
	_, failure := runToolWindow(ctx, tool, true, func() string {
		if cid == "" {
			return "login_required"
		}
		if err := startToolWebview(mode, arg); err != nil {
			return "unavailable"
		}
		return ""
	})
	return failure
}
func deckOverlay(ctx context.Context, c core.DeckCommand, cid string) string {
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
		overlayChanges.Lock()
		err := core.SetOverlayLayerMode(c.ID, c.Mode)
		overlayChanges.Unlock()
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
	overlayChanges.Lock()
	if c.Action == "overlay.capture" {
		next, err := core.SetOverlayLayerCapture(c.ID, *c.Enabled)
		overlayChanges.Unlock()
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
		overlayChanges.Unlock()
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
				overlayChanges.Unlock()
				return "login_required"
			}
			channel = cid
		}
		err := changeOverlayVisibility(layer, show, channel)
		overlayChanges.Unlock()
		if err != nil {
			return "unavailable"
		}
		return deckWait(ctx, func() bool { return core.OverlayLayerOpen(c.ID) == show })
	}
	overlayChanges.Unlock()
	return "not_found"
}

func setDeckTheme(expected, theme string) string {
	if (expected != "dark" && expected != "light") || (theme != "dark" && theme != "light") || expected == theme {
		return "invalid_action"
	}
	dockSettingsPatchMu.Lock()
	defer dockSettingsPatchMu.Unlock()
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
	broadcastDockEvent("theme", theme)
	return ""
}
