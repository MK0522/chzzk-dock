package streamdeck

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestDeckLiveReadback(t *testing.T) {
	const channel = "this_is_test_channel"
	onAir := true
	live := DeckLive{FetchLive: func(context.Context, string) *bool { return &onAir }}
	current := true
	paused := false
	wrongReadback := false
	writes, reads := 0, 0
	req := func(_ context.Context, method, path string, body io.Reader, mime string) (int, []byte, error) {
		if !strings.HasPrefix(path, "/manage/v1/channels/"+channel+"/") {
			t.Fatal("unexpected URL")
		}
		if method != "GET" {
			if body == nil || mime != "application/json" {
				t.Fatal("missing body")
			}
			writes++
			return 200, []byte(`{"code":200}`), nil
		}
		reads++
		switch {
		case wrongReadback:
			return 200, []byte(`{"code":200,"content":{}}`), nil
		case strings.HasSuffix(path, "/pause-active"):
			if paused {
				return 200, []byte(`{"code":200,"content":{"active":true}}`), nil
			}
			return 200, []byte(`{"code":200,"content":{"active":false}}`), nil
		case strings.HasSuffix(path, "/chat-mode"):
			return 200, []byte(`{"code":200,"content":{"chatEmojiMode":true,"chatSlowModeSec":10}}`), nil
		default:
			t.Fatal("unexpected read")
			return 0, nil, nil
		}
	}
	run := func(c DeckCommand, want string) {
		if actual := live.Run(context.Background(), c, channel, req, func() bool { return current }); actual != want {
			t.Fatalf("%s got %q wanted %q", c.Action, actual, want)
		}
	}
	yes, no := true, false
	sec, bad := 10, 12
	run(DeckCommand{Action: "state"}, "")
	if reads != 0 {
		t.Fatal("local state made network request")
	}
	run(DeckCommand{Action: "state", Groups: []string{"chat", "remote"}}, "")
	run(DeckCommand{Action: "state", Groups: []string{"chat", "remote"}}, "")
	if reads != 2 {
		t.Fatalf("cache unavailable, reads %d", reads)
	}
	snapshot := live.Snapshot(channel)
	if snapshot.EmojiOnly == nil || !*snapshot.EmojiOnly || snapshot.SlowSec == nil || *snapshot.SlowSec != 10 || snapshot.Paused == nil || *snapshot.Paused {
		t.Fatal("invalid readback")
	}
	if live.Snapshot("another").EmojiOnly != nil {
		t.Fatal("cross-channel state")
	}
	run(DeckCommand{Action: "chat.emoji", ChannelID: "another", Enabled: &yes}, "channel_changed")
	run(DeckCommand{Action: "chat.slow", ChannelID: channel, SlowSec: &bad}, "invalid_action")
	run(DeckCommand{Action: "chat.slow", ChannelID: channel, SlowSec: &sec}, "")
	run(DeckCommand{Action: "chat.emoji", ChannelID: channel, Enabled: &no}, "unconfirmed")
	run(DeckCommand{Action: "remote.pause", ChannelID: channel, Active: &yes}, "unconfirmed")
	paused = true
	run(DeckCommand{Action: "remote.pause", ChannelID: channel, Active: &yes}, "")
	run(DeckCommand{Action: "remote.skip", ChannelID: channel}, "paused")
	paused = false
	run(DeckCommand{Action: "remote.skip", ChannelID: channel}, "")
	wrongReadback = true
	run(DeckCommand{Action: "remote.skip", ChannelID: channel}, "unknown_state")
	run(DeckCommand{Action: "chat.emoji", ChannelID: channel, Enabled: &yes}, "unconfirmed")
	if s := live.Snapshot(channel); s.EmojiOnly != nil || s.SlowSec != nil || s.Paused != nil {
		t.Fatal("unknown was mapped to off")
	}
	current = false
	run(DeckCommand{Action: "chat.emoji", ChannelID: channel, Enabled: &yes}, "channel_changed")
	if writes != 6 {
		t.Fatalf("unexpected retries or unsafe writes %d", writes)
	}
	live.state.EmojiOnly = &yes
	live.chatAt = time.Now().Add(-20 * time.Second)
	if live.Snapshot(channel).EmojiOnly != nil {
		t.Fatal("stale leakage")
	}
}

func TestDeckLiveStatusWire(t *testing.T) {
	var live DeckLive
	raw, err := json.Marshal(live.Snapshot("channel"))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if v, ok := fields["isLive"]; !ok || v != nil {
		t.Fatal("initial status must be explicit null, not missing or false")
	}
}

func TestDeckLiveRemotePolling(t *testing.T) {
	const channel = "one"
	calls := 0
	no := false
	var result *bool = &no
	current := true
	d := DeckLive{FetchLive: func(ctx context.Context, c string) *bool {
		if _, ok := ctx.Deadline(); !ok || c != channel {
			t.Fatal("unbounded or wrong channel")
		}
		calls++
		return result
	}}
	req := func(_ context.Context, method, path string, _ io.Reader, _ string) (int, []byte, error) {
		if method != "GET" {
			t.Fatal("unexpected write")
		}
		return 200, []byte(`{"code":200,"content":{"active":false,"chatEmojiMode":false,"chatSlowModeSec":0}}`), nil
	}
	run := func(groups ...string) {
		t.Helper()
		err := d.Run(context.Background(), DeckCommand{Action: "state", Groups: groups}, channel, req, func() bool { return current })
		if err != "" {
			t.Fatal(err)
		}
	}
	run()
	run("chat")
	if calls != 0 || d.Snapshot(channel).IsLive != nil {
		t.Fatal("non-remote polled public live state")
	}
	run("remote")
	run("remote")
	if got := d.Snapshot(channel).IsLive; calls != 1 || got == nil || *got {
		t.Fatal("explicit offline not cached")
	}
	if got := d.Snapshot("two").IsLive; got != nil {
		t.Fatal("channel leak")
	}
	d.liveAt = time.Now().Add(-16 * time.Second)
	if got := d.Snapshot(channel).IsLive; got != nil {
		t.Fatal("stale state leaked")
	}
	result = nil
	run("remote")
	if calls != 2 || d.Snapshot(channel).IsLive != nil {
		t.Fatal("lookup failure treated as off")
	}
	d.liveAt = time.Now().Add(-6 * time.Second)
	yes := true
	result = &yes
	run("remote")
	if got := d.Snapshot(channel).IsLive; calls != 3 || got == nil || !*got {
		t.Fatal("live state failed")
	}
}

func TestDeckBroadcastChannelChange(t *testing.T) {
	current := true
	calls := 0
	live := DeckLive{FetchLive: func(ctx context.Context, c string) *bool {
		calls++
		current = false
		no := false
		return &no
	}}
	request := func(_ context.Context, method, path string, _ io.Reader, _ string) (int, []byte, error) {
		return 200, []byte(`{"code":200,"content":{"active":false}}`), nil
	}
	run := func(channel string) string {
		return live.Run(context.Background(), DeckCommand{Action: "state", Groups: []string{"remote"}}, channel, request, func() bool { return current })
	}
	if got := run(""); got != "login_required" || calls != 0 {
		t.Fatal("logged-out caller queried live state")
	}
	if got := run("old"); got != "channel_changed" || calls != 1 {
		t.Fatal("must detect change during lookup")
	}
	for _, channel := range []string{"", "old", "new"} {
		if live.Snapshot(channel).IsLive != nil {
			t.Fatalf("leaked stale isLive to %q", channel)
		}
	}
}

func TestDeckRemoteCommandsRequireFreshBroadcast(t *testing.T) {
	const cid = "fixture-channel"
	no, yes := false, true
	for _, cmd := range []DeckCommand{
		{Action: "remote.pause", ChannelID: cid, Active: &yes},
		{Action: "remote.pause", ChannelID: cid, Active: &no},
		{Action: "remote.skip", ChannelID: cid},
	} {
		for _, tc := range []struct {
			fresh *bool
			err   string
		}{{&no, "offline"}, {nil, "unknown_state"}} {
			checks, calls := 0, 0
			d := DeckLive{channel: cid, state: DeckLiveState{IsLive: &yes}, liveAt: time.Now(), FetchLive: func(context.Context, string) *bool { checks++; return tc.fresh }}
			request := func(context.Context, string, string, io.Reader, string) (int, []byte, error) {
				calls++
				return 200, nil, nil
			}
			got := d.Run(context.Background(), cmd, cid, request, func() bool { return true })
			if got != tc.err || checks != 1 || calls != 0 || d.Snapshot(cid).IsLive != tc.fresh {
				t.Errorf("%s: cached ON, expected %s with one fresh check and no remote calls; got %q checks=%d calls=%d", cmd.Action, tc.err, got, checks, calls)
			}
		}
	}
}
