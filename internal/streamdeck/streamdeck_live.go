package streamdeck

import (
	"chzzk-dock/internal/party"
	"chzzk-dock/internal/core"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Read only the requested groups; local polling never contacts CHZZK.
type DeckLiveState struct {
	IsLive    *bool `json:"isLive"`
	EmojiOnly *bool `json:"emojiOnly"`
	SlowSec   *int  `json:"slowSec"`
	Paused    *bool `json:"paused"`
}

type DeckLive struct {
	FetchLive        func(context.Context, string) *bool
	liveAt           time.Time
	network          sync.Mutex
	mu               sync.Mutex
	channel          string
	state            DeckLiveState
	chatAt, remoteAt time.Time
}

func (d *DeckLive) Snapshot(channel string) DeckLiveState {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.channel != channel || channel == "" {
		return DeckLiveState{}
	}
	state := d.state
	if time.Since(d.liveAt) > 15*time.Second {
		state.IsLive = nil
	}
	if time.Since(d.chatAt) > 15*time.Second {
		state.EmojiOnly, state.SlowSec = nil, nil
	}
	if time.Since(d.remoteAt) > 15*time.Second {
		state.Paused = nil
	}
	return state
}

// request and current refer to one immutable app login, not client credentials.
func (d *DeckLive) Run(ctx context.Context, cmd DeckCommand, channel string, request party.PartyRequest, current func() bool) string {
	if channel == "" {
		return "login_required"
	}
	if cmd.Action != "state" && cmd.ChannelID != channel {
		return "channel_changed"
	}
	if cmd.Action == "remote.pause" && cmd.Active == nil {
		return "invalid_action"
	}
	if !d.network.TryLock() {
		return "busy"
	}
	defer d.network.Unlock()
	if !current() {
		return "channel_changed"
	}
	d.mu.Lock()
	if channel != d.channel {
		d.channel = channel
		d.state = DeckLiveState{}
		d.chatAt, d.remoteAt, d.liveAt = time.Time{}, time.Time{}, time.Time{}
	}
	readChat := slices.Contains(cmd.Groups, "chat") && time.Since(d.chatAt) >= 5*time.Second
	remoteGroup := slices.Contains(cmd.Groups, "remote")
	readRemote := remoteGroup && time.Since(d.remoteAt) >= 5*time.Second
	remoteCommand := cmd.Action == "remote.skip" || cmd.Action == "remote.pause"
	readLive := remoteCommand || cmd.Action == "state" && remoteGroup && time.Since(d.liveAt) >= 5*time.Second
	d.mu.Unlock()
	var onAir *bool
	if readLive {
		if d.FetchLive != nil && current() && ctx.Err() == nil {
			statusCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			onAir = d.FetchLive(statusCtx, channel)
			if statusCtx.Err() != nil {
				onAir = nil
			}
			cancel()
		}
		if !current() {
			return "channel_changed"
		}
		d.mu.Lock()
		d.state.IsLive, d.liveAt = onAir, time.Now()
		d.mu.Unlock()
	}
	if remoteCommand {
		if onAir == nil {
			return "unknown_state"
		}
		if !*onAir {
			return "offline"
		}
	}

	call := func(method, path string, payload any, dst any) bool {
		if !current() || ctx.Err() != nil {
			return false
		}
		var body []byte
		if payload != nil {
			var err error
			if body, err = json.Marshal(payload); err != nil {
				return false
			}
		}
		status, data, err := core.RequestManagementJSON(ctx, request, method, core.ManagementPath(channel, path), body)
		if err != nil || status != http.StatusOK || !current() {
			return false
		}
		content, ok := core.ManagementContent(data)
		return ok && (dst == nil || json.Unmarshal(content, dst) == nil)
	}
	sent := true
	switch cmd.Action {
	case "state":
	case "chat.emoji":
		if cmd.Enabled == nil {
			return "invalid_action"
		}
		sent = call("PATCH", core.ManageChatMode+"/emoji", core.ChatModeFields{ChatEmojiMode: cmd.Enabled}, nil)
		readChat = true
	case "chat.slow":
		if cmd.SlowSec == nil || !slices.Contains([]int{0, 3, 5, 10, 30, 60, 120, 300}, *cmd.SlowSec) {
			return "invalid_action"
		}
		sent = call("PATCH", core.ManageChatMode+"/slow", core.ChatModeFields{ChatSlowModeSec: cmd.SlowSec}, nil)
		readChat = true
	case "remote.pause":
		sent = call("PUT", core.ManageDonationPause, core.DonationPauseFields{Active: cmd.Active}, nil)
		readRemote = true
	case "remote.skip":
		readRemote = true
	default:
		return "invalid_action"
	}
	outcome := ""
	if readRemote {
		var v core.DonationPauseFields
		if !call("GET", core.ManageDonationPause, nil, &v) {
			v.Active = nil
		}
		d.mu.Lock()
		d.state.Paused, d.remoteAt = v.Active, time.Now()
		d.mu.Unlock()
		if cmd.Action == "remote.pause" && (v.Active == nil || *cmd.Active != *v.Active) {
			outcome = "unconfirmed"
		}
		if cmd.Action == "remote.skip" {
			if reason := v.CommandBlockReason(); reason != "" {
				return reason
			}
			sent = call("POST", core.ManageDonationCommand, core.DonationCommandFields{Command: "SKIP"}, nil)
		}
	}
	if readChat {
		var v core.ChatModeFields
		if !call("GET", core.ManageChatMode, nil, &v) || !v.Complete() {
			v.ChatEmojiMode, v.ChatSlowModeSec = nil, nil
		}
		d.mu.Lock()
		d.state.EmojiOnly, d.state.SlowSec, d.chatAt = v.ChatEmojiMode, v.ChatSlowModeSec, time.Now()
		d.mu.Unlock()
		if cmd.Action == "chat.emoji" && (v.ChatEmojiMode == nil || *cmd.Enabled != *v.ChatEmojiMode) ||
			cmd.Action == "chat.slow" && (v.ChatSlowModeSec == nil || *cmd.SlowSec != *v.ChatSlowModeSec) {
			outcome = "unconfirmed"
		}
	}
	if !current() {
		d.mu.Lock()
		d.state = DeckLiveState{}
		d.channel = ""
		d.mu.Unlock()
		return "channel_changed"
	}
	if !sent {
		return "unconfirmed"
	}
	return outcome
}
