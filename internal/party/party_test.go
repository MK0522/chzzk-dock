package party

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"
)

const partyFixture = `{"code":200,"content":{"participating":true,"info":{"partyNo":7,"status":"ACTIVE","host":{"partyMemberNo":1,"channelId":"host","channelImageUrl":"img"},"guests":[{"partyMemberNo":2,"channelId":"guest"}]}}}`
const eligibleFixture = `{"code":200,"content":{"availablePartyMemberList":[{"partyMemberNo":2,"channelId":"guest","type":"GUEST"},{"partyMemberNo":1,"channelId":"host","type":"HOST"}]}}`

func TestPartyMembership(t *testing.T) {
	var p PartyState
	if err := json.Unmarshal([]byte(partyFixture), &p); err != nil {
		t.Fatal(err)
	}
	if !p.ActiveHost("host", 7) || p.HostedBy("guest", 7) || p.HostedBy("host", 8) || (*PartyState)(nil).HostedBy("host", 7) {
		t.Fatal("host scope")
	}
	p.Content.Info.Status = " Waiting "
	if p.ActiveHost("host", 7) || !p.HostedBy("host", 7) {
		t.Fatal("waiting is not an active party")
	}
	p.Content.Info.Status = "ACTIVE"
	roster := p.Members("guest")
	if len(roster) != 2 || !roster[0].IsHost || roster[0].IsMe || !roster[1].IsMe || roster[0].ChannelImageURL != "img" {
		t.Fatalf("roster: %+v", roster)
	}
	host := partyMemberRaw{PartyMemberNo: 1, ChannelID: "host", Type: "HOST", ChannelImageURL: "img"}
	guest := partyMemberRaw{PartyMemberNo: 2, ChannelID: "guest", Type: "GUEST"}
	valid := func(s string) bool { return s == "host" || s == "guest" }
	for _, tc := range []struct {
		name   string
		list   []partyMemberRaw
		expect bool
	}{
		{"empty", []partyMemberRaw{}, true}, {"missing", nil, false}, {"partial", []partyMemberRaw{guest}, true},
		{"both", []partyMemberRaw{guest, host}, true}, {"duplicate", []partyMemberRaw{host, host}, false},
		{"role", []partyMemberRaw{{PartyMemberNo: 2, ChannelID: "guest", Type: "HOST"}}, false},
		{"swapped ID", []partyMemberRaw{{PartyMemberNo: 1, ChannelID: "guest", Type: "GUEST"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			members, ok := p.EligibleMembers(PartyEligibility{Members: tc.list}, valid)
			if ok != tc.expect || ok && (members == nil || len(members) != len(tc.list)) {
				t.Fatalf("members=%v ok=%v", members, ok)
			}
			for i, m := range members {
				if m.ChannelID != tc.list[i].ChannelID || m.ChannelImageURL != "" || m.IsMe != m.IsHost || m.IsHost != (m.ChannelID == "host") {
					t.Fatal(m)
				}
			}
		})
	}
}

func TestPartyMutationIsolation(t *testing.T) {
	release, ok := BeginPartyMutation("a")
	if !ok {
		t.Fatal("no initial lock")
	}
	if _, ok := BeginPartyMutation("a"); ok {
		t.Fatal("double lock")
	}
	other, ok := BeginPartyMutation("b")
	if !ok {
		t.Fatal("unrelated account blocked")
	}
	other()
	release()
	unlock, ok := BeginPartyMutation("a")
	if !ok {
		t.Fatal("not released")
	}
	unlock()
}

func TestPartyLiveProjection(t *testing.T) {
	partyMemberLive.Lock()
	until := time.Now().Add(time.Minute)
	partyMemberLive.records["cached-test"] = partyMemberLiveRecord{live: true, refreshAt: until, expires: until}
	partyMemberLive.Unlock()
	defer func() {
		partyMemberLive.Lock()
		delete(partyMemberLive.records, "cached-test")
		partyMemberLive.Unlock()
	}()
	members := []PartyMember{{ChannelID: "cached-test", PartyMemberNo: 1}, {ChannelID: "cached-test", PartyMemberNo: 0}, {ChannelID: "bad", PartyMemberNo: 2}}
	ApplyPartyMemberLive(members, func(ch string) bool { return ch == "cached-test" }, func(context.Context, string) (string, error) { return "", errors.New("no network") }, nil)
	if !members[0].Live || members[1].Live || members[2].Live {
		t.Fatalf("%+v", members)
	}
}

func TestPartyLiveRefreshBounded(t *testing.T) {
	const ch = "test-live-refresh"
	members := []PartyMember{{ChannelID: ch, PartyMemberNo: 1}}
	defer func() {
		partyMemberLive.Lock()
		defer partyMemberLive.Unlock()
		delete(partyMemberLive.records, ch)
		delete(partyMemberLive.inFlight, ch)
	}()
	cache := func() partyMemberLiveRecord {
		partyMemberLive.Lock()
		defer partyMemberLive.Unlock()
		return partyMemberLive.records[ch]
	}
	project := func(v partyMemberLiveRecord) bool {
		partyMemberLive.Lock()
		partyMemberLive.records[ch] = v
		partyMemberLive.inFlight[ch] = "pending"
		partyMemberLive.Unlock()
		ApplyPartyMemberLive(members, func(string) bool { return true }, nil, nil)
		return members[0].Live
	}
	read := func(status string, err error) {
		readPartyMemberLive(ch, func(context.Context, string) (string, error) { return status, err })
	}
	read("", context.DeadlineExceeded)
	if cache().live {
		t.Fatal("failed initial lookup showed live")
	}
	read("OPEN", nil)
	v := cache()
	if v.expires.Sub(v.refreshAt) != 30*time.Second {
		t.Fatal("wrong grace period")
	}
	v.refreshAt = time.Now().Add(-time.Second)
	if !project(v) {
		t.Fatal("ring dropped during refresh")
	}
	read("", context.DeadlineExceeded)
	read("UNKNOWN", nil)
	if got := cache(); !got.live || !got.expires.Equal(v.expires) {
		t.Fatal("error changed or extended the last confirmed state")
	}
	v.expires = time.Now().Add(-time.Second)
	if project(v) {
		t.Fatal("expired live retained")
	}
	for _, status := range []string{"CLOSE", "CLOSED"} {
		read("OPEN", nil)
		read(status, nil)
		if cache().live {
			t.Fatal("closed channel still live")
		}
	}
}

func TestPartyLiveEarlyUpdates(t *testing.T) {
	members := []PartyMember{{ChannelID: "early-a", PartyMemberNo: 1}, {ChannelID: "early-b", PartyMemberNo: 2}, {ChannelID: "early-c", PartyMemberNo: 3}}
	t.Cleanup(func() {
		partyMemberLive.Lock()
		defer partyMemberLive.Unlock()
		for _, m := range members {
			delete(partyMemberLive.records, m.ChannelID)
		}
	})
	started := make(chan string, 6)
	release := make(chan struct{}, 3)
	events := make(chan string, 6)
	fetch := func(ctx context.Context, ch string) (string, error) {
		started <- ch
		select {
		case <-release:
			return "OPEN", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	project := func() {
		ApplyPartyMemberLive(members, func(string) bool { return true }, fetch, func(key string, live bool) {
			if !live {
				key = "off:" + key
			}
			events <- key
		})
	}
	next := func(c <-chan string) string {
		t.Helper()
		select {
		case s := <-c:
			return s
		case <-time.After(time.Second):
			t.Fatal("expected live result without another roster poll")
			return ""
		}
	}
	project()
	keys := map[string]bool{}
	for _, m := range members {
		if m.Live || len(m.LiveLookup) != 24 || keys[m.LiveLookup] {
			t.Fatal("unknown state or duplicate ticket", m)
		}
		keys[m.LiveLookup] = true
	}
	next(started)
	next(started)
	project()
	for _, m := range members {
		if !keys[m.LiveLookup] {
			t.Fatal("in-flight lookup not reused")
		}
	}
	select {
	case <-started:
		t.Fatal("more than two concurrent reads")
	default:
	}
	release <- struct{}{}
	first := next(events)
	if !keys[first] {
		t.Fatal("early update missing")
	}
	delete(keys, first)
	next(started)
	release <- struct{}{}
	release <- struct{}{}
	for range 2 {
		k := next(events)
		if !keys[k] {
			t.Fatal("invalid or duplicate completion")
		}
		delete(keys, k)
	}
	project()
	for _, m := range members {
		if !m.Live || m.LiveLookup != "" {
			t.Fatal("cache failed to render immediately")
		}
	}
	select {
	case <-started:
		t.Fatal("fresh cache refetched")
	default:
	}
}

func TestPartyDonationUncertainStart(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	current := true
	starts := 0
	req := func(_ context.Context, method, path string, body io.Reader, contentType string) (int, []byte, error) {
		switch method + " " + path {
		case "GET /manage/v1/channels/host/party":
			return 200, []byte(partyFixture), nil
		case "GET /manage/v1/channels/host/parties/7/donation/status":
			return 200, []byte(`{"code":200,"content":{"donationDisplayStatus":"OFF"}}`), nil
		case "GET /manage/v1/channels/host/parties/7/donation/available-members":
			return 200, []byte(eligibleFixture), nil
		case "POST /manage/v1/channels/host/parties/7/donation/start":
			starts++
			var data PartyDonationStart
			if contentType != "application/json" || json.NewDecoder(body).Decode(&data) != nil || !slices.Equal(data.MemberNos, []int64{2, 1}) || data.Teams == nil || data.Ranks == nil {
				t.Fatal("wire payload changed")
			}
			return 0, nil, context.DeadlineExceeded
		default:
			t.Fatalf("unexpected: %s %s", method, path)
			return http.StatusBadRequest, nil, nil
		}
	}
	scope := NewPartyDonationScope(context.Background(), "host", 7, func() bool { return current }, func(s string) bool { return s == "host" || s == "guest" }, req)
	settings := PartyDonationStart{Mode: "SOLO_PLAY", Distribution: "SAME_FOR_ALL", Minimum: 1000, Message: 1000, MemberNos: []int64{1, 2}}
	if _, failure := scope.Start(settings); failure == nil || failure.Kind != PartyDonationUpstream || starts != 1 {
		t.Fatalf("first: %v %d", failure, starts)
	}
	if _, failure := scope.Start(settings); failure == nil || failure.Kind != PartyDonationConflict || starts != 1 {
		t.Fatalf("retry: %v %d", failure, starts)
	}
	current = false
	if _, err := scope.activeHost(); err == nil {
		t.Fatal("accepted stale account")
	}
}

func TestPartyDistributionOrder(t *testing.T) {
	a, b := int64(13), int64(29)
	quote := donationQuote{
		SettingNo: 9, Mode: "TEAM_PLAY", Distribution: "FREE",
		Slots:        []donationSlot{{No: 81, Rank: 1, Amount: &a}, {No: 74, Rank: 2, Amount: &b}},
		Teams:        []donationTeamRecipient{{No: 11, Name: "B"}, {No: 22, Name: "A"}},
		Participants: []donationRecipient{{No: 11, Name: "B"}, {No: 22, Name: "A"}},
	}
	call := func(_ context.Context, method, path string, body io.Reader, _ string) (int, []byte, error) {
		var pair map[string]int64
		if method != "POST" || path != "/manage/v1/channels/host/party-donation/distribution/team/calc" || json.NewDecoder(body).Decode(&pair) != nil ||
			map[int64]int64{22: 81, 11: 74}[pair["partyDonationTeamNo"]] != pair["partyDonationDistributionNo"] {
			t.Fatal("team/slot mismatch", pair)
		}
		return 200, []byte(`{"code":200,"content":{"participantList":[{"partyDonationParticipantNo":1,"distributedAmount":1}]}}`), nil
	}
	scope := NewPartyDonationScope(context.Background(), "host", 7, func() bool { return true }, nil, call)
	for _, mode := range []string{"TEAM_PLAY", "SOLO_PLAY"} {
		quote.Mode = mode
		choices := []donationChoice{{Rank: 2, No: 11}, {Rank: 1, No: 22}}
		original := slices.Clone(choices)
		preview, plan, err := scope.makePreview(quote, choices)
		if err != nil || !slices.Equal(choices, original) || preview.Rows[0].Name != "A" || preview.Rows[1].Name != "B" {
			t.Fatalf("%s preview or input changed: %v", mode, err)
		}
		slices.Reverse(original)
		again, _, err := scope.makePreview(quote, original)
		if err != nil || preview.Digest == "" || preview.Digest != again.Digest {
			t.Fatal("order changed digest", mode)
		}
		want := `[{"partyDonationParticipantNo":22,"rank":1},{"partyDonationParticipantNo":11,"rank":2}]`
		if mode == "TEAM_PLAY" {
			want = `[{"partyDonationDistributionNo":81,"partyDonationTeamNo":22,"rank":1},{"partyDonationDistributionNo":74,"partyDonationTeamNo":11,"rank":2}]`
		}
		if raw, err := json.Marshal(plan); err != nil || string(raw) != want {
			t.Fatalf("%s plan: %s", mode, raw)
		}
		choices[0].No = 22
		if _, bad, err := scope.makePreview(quote, choices); err == nil || bad != nil {
			t.Fatal("duplicate receiver returned a plan", mode)
		}
	}
}
