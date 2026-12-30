package core

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCollabSnapshotInterleavedTimes(t *testing.T) {
	var b publicCollabBuffer
	a, c := strings.Repeat("a", 32), strings.Repeat("c", 32)
	now := time.Now()
	base := now.Add(-time.Minute).UnixMilli()
	config, _ := json.Marshal(map[string]any{"enabled": true, "channels": []map[string]any{{"id": a, "mine": true}, {"id": c}}})
	b.configure(now, "qa", config)
	send := func(events ...publicCollabEvent) {
		data, _ := json.Marshal(map[string]any{"page": b.pageToken, "events": events})
		b.accept(now, "qa", string(data))
	}
	row := func(id uint64, ch string, dt int64, after uint64) publicCollabEvent {
		if dt != 0 {
			dt += base
		}
		return publicCollabEvent{AfterID: after, publicCollabRow: publicCollabRow{ID: id, Channel: ch, Text: "same", Nick: "n", SentAt: dt, History: true}}
	}
	send(row(1, a, 30, 0), row(2, a, 0, 1), row(3, a, 10, 0), row(4, a, 20, 0))
	send(row(5, c, 15, 0), row(6, c, 25, 0), row(7, c, 0, 1))
	var ids []uint64
	for _, r := range b.project(true).Rows {
		ids = append(ids, r.ID)
	}
	if !slices.Equal(ids, []uint64{7, 3, 5, 4, 6, 1, 2}) || b.byID[2].SentAt != 0 {
		t.Fatal(ids)
	}
}

func TestCollabInitialReplay(t *testing.T) {
	raw := os.Getenv("COLLAB_CLOCKS")
	var input struct {
		Config json.RawMessage
		Events []publicCollabEvent
	}
	if raw == "" {
		const channel = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		input.Config = json.RawMessage(`{"enabled":true,"channels":[{"id":"` + channel + `","mine":true}]}`)
		for i, text := range []string{"history", "live"} {
			input.Events = append(input.Events, publicCollabEvent{publicCollabRow: publicCollabRow{
				ID: uint64(i + 1), Channel: channel, Nick: "fixture", Text: text, History: i == 0,
			}})
		}
	} else if err := json.Unmarshal([]byte(raw), &input); err != nil {
		t.Fatal(err)
	}
	var b publicCollabBuffer
	b.configure(time.Now(), "clock", input.Config)
	for _, e := range input.Events {
		data, err := json.Marshal(map[string]any{"page": b.pageToken, "events": []publicCollabEvent{e}})
		if err != nil {
			t.Fatal(err)
		}
		b.accept(time.Now(), "clock", string(data))
	}
	d := b.project(true)
	if len(d.Rows) != len(input.Events) {
		t.Fatal("missing rows")
	}
	if raw != "" {
		wire, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if os.Getenv("GITHUB_ACTIONS") != "true" {
			fmt.Println("RESULT", string(wire))
		}
	} else if d.Rows[0].Text != "history" || d.Rows[1].Text != "live" {
		t.Fatal("initial replay must precede live messages")
	}
}

func TestCollabFullHistoryPages(t *testing.T) {
	var b publicCollabBuffer
	id := strings.Repeat("a", 32)
	now := time.Now()
	config, _ := json.Marshal(map[string]any{"enabled": true, "lifetime": 5, "channels": []map[string]any{{"id": id, "mine": true}}})
	b.configure(now, "qa", config)
	send := func(e publicCollabEvent) publicCollabDelta {
		data, _ := json.Marshal(map[string]any{"page": b.pageToken, "events": []publicCollabEvent{e}})
		return b.accept(now, "qa", string(data))
	}
	for i := uint64(1); i <= 954; i++ {
		d := send(publicCollabEvent{publicCollabRow: publicCollabRow{ID: i, Channel: id, Text: "a", Nick: "n", History: i <= 653}, Held: i > 653})
		if len(d.Rows) != 1 || d.Rows[0].ID != i {
			t.Fatal(i)
		}
	}
	if len(b.byID) != 953 || b.byID[654] != nil || b.byID[1] == nil {
		t.Fatal("wrong retained rows")
	}
	send(publicCollabEvent{publicCollabRow: publicCollabRow{ID: 1, Channel: id}, Painted: true})
	if d := b.expire(now.Add(6 * time.Second)); !slices.Equal(d.Remove, []uint64{1}) {
		t.Fatal(d)
	}
	_, d := b.configure(now, "qa", []byte("{}"))
	if len(b.byID) != 0 || !d.Reset || b.all.Len() != 0 {
		t.Fatal("reset")
	}
}

func TestCollabViewKeepsPagingOnRosterChange(t *testing.T) {
	b := &publicCollabBuffer{owner: "own"}
	v := &collabView{}
	a, end := collabViewKey{10, 1}, collabViewKey{20, 2}
	for _, layout := range []string{"A", "B", "C"} {
		v.rebuild(b, []string{"own", "old", "kept"}, layout, "")
		p := &v.panes[v.groups["kept"]]
		p.anchor, p.retiredEnd = a, end
		v.rebuild(b, []string{"own", "kept", "new"}, layout, "")
		p = &v.panes[v.groups["kept"]]
		if p.anchor != a || p.retiredEnd != end {
			t.Fatalf("layout %s: surviving pane lost paging after roster update", layout)
		}
		if layout == "C" && v.panes[v.groups["new"]].anchor.id != 0 {
			t.Fatal("new channel inherited the prior pane's anchor")
		}
		next := "C"
		if layout == "C" {
			next = "A"
		}
		v.rebuild(b, []string{"own", "kept", "new"}, next, "")
		if v.panes[v.groups["kept"]].anchor.id != 0 {
			t.Fatalf("layout %s: new layout inherited old anchor", next)
		}
	}
}

func TestCollabViewerNotifyDrainPreservesRowsAndTerminalOrder(t *testing.T) {
	q := make(chan collabViewerUpdate, 4)
	room := &collabViewerSource{channel: "room"}
	for _, start := range []uint64{1, 301} {
		rows := make([]publicCollabRow, 300)
		for i := range rows {
			rows[i].ID = start + uint64(i)
		}
		q <- collabViewerUpdate{source: room, rows: rows}
	}
	q <- collabViewerUpdate{source: room, unavailable: true}
	q <- collabViewerUpdate{source: room} // Empty ready updates remain lifecycle control.
	var d collabViewerNotifyDrain
	var steps, rowsThisTurn, count, controls, completed int
	apply := func(u collabViewerUpdate, final bool) {
		steps++
		rowsThisTurn += len(u.rows)
		if u.source != room || len(u.rows) > collabMaxBatch {
			t.Fatalf("wrong source or chunk length: %+v", u)
		}
		if len(u.rows) == 0 {
			controls++
			if !final || count != 600 || u.unavailable != (controls == 1) {
				t.Fatalf("control changed order after %d messages: %+v", count, u)
			}
		} else {
			for _, r := range u.rows {
				count++
				if r.ID != uint64(count) {
					t.Fatalf("rows lost, duplicated or reordered at %d, got %d", count, r.ID)
				}
			}
			if final {
				completed++
				if count%300 != 0 {
					t.Fatalf("room marked ready before full packet at row %d", count)
				}
			}
		}
	}
	if !d.drain(q, apply) || steps != 8 || rowsThisTurn > 8*collabMaxBatch || completed != 1 || controls != 0 {
		t.Fatalf("unbounded turn: steps=%d, rows=%d, completed=%d, controls=%d", steps, rowsThisTurn, completed, controls)
	}
	steps, rowsThisTurn = 0, 0
	if d.drain(q, apply) || count != 600 || steps != 4 || completed != 2 || controls != 2 || d.remainder.source != nil {
		t.Fatalf("follow-up incomplete: steps=%d, rows=%d, count=%d, completed=%d, controls=%d", steps, rowsThisTurn, count, completed, controls)
	}
}

func TestCollabViewerNotifyDrainDoesNotWaitForLatePacket(t *testing.T) {
	q := make(chan collabViewerUpdate, 2)
	var d collabViewerNotifyDrain
	if d.drain(q, func(collabViewerUpdate, bool) { t.Fatal("empty queue called apply") }) {
		t.Fatal("empty queue rescheduled")
	}
	q <- collabViewerUpdate{rows: []publicCollabRow{{ID: 1}}}
	if !d.drain(q, func(update collabViewerUpdate, final bool) {
		if !final || len(update.rows) != 1 || update.rows[0].ID != 1 {
			t.Fatal("first row was not dispatched immediately")
		}
		q <- collabViewerUpdate{rows: []publicCollabRow{{ID: 2}}}
	}) {
		t.Fatal("newly queued row lost its wake")
	}
	if d.drain(q, func(update collabViewerUpdate, final bool) {
		if !final || len(update.rows) != 1 || update.rows[0].ID != 2 {
			t.Fatal("late row not reserved for next turn")
		}
	}) {
		t.Fatal("finished drain claims more")
	}
}

func TestCollabViewerNotifyEvalKeepsSequencesAndControlBarrier(t *testing.T) {
	var calls []string
	eval := func(body string) { calls = append(calls, body) }
	b := collabViewerEvalBatch{eval: eval}
	s := publicCollabWebViewSync{}
	pkt := func(seq uint64, pending int) string {
		return s.update(nil, publicCollabDelta{Page: "page-1", View: &collabViewPacket{Rev: 9, Seq: seq, Pending: pending}}, false)
	}
	first, second, third := pkt(15, 3), pkt(16, 4), pkt(17, 7)
	b.add("")
	b.add(first)
	b.add(second)
	b.flush()
	const fallback = `window.__dockCollabSource?.("page-1","room",true);`
	eval(fallback)
	b.add("")
	b.add(third)
	b.flush()
	b.flush()
	expected := []string{collabViewerEvalTry + first + collabViewerEvalCatch + collabViewerEvalTry + second + collabViewerEvalCatch, fallback, third}
	if !slices.Equal(calls, expected) || !strings.Contains(calls[0], `"seq":15,"newest":0,"pending":3`) || !strings.Contains(calls[0], `"seq":16,"newest":0,"pending":4`) {
		t.Fatalf("unexpected dispatch: %v", calls)
	}
}

func TestCollabViewerNotifyEvalBoundNeverDropsLargeUpdate(t *testing.T) {
	var calls []string
	b := collabViewerEvalBatch{eval: func(body string) { calls = append(calls, body) }}
	first := "first" + strings.Repeat("a", collabViewerEvalBudget/2)
	second := "second" + strings.Repeat("b", collabViewerEvalBudget/2)
	huge := "huge" + strings.Repeat("c", collabViewerEvalBudget)
	b.add(first)
	b.add(second)
	b.add(huge)
	b.add("last")
	b.flush()
	if !slices.Equal(calls, []string{first, second, huge, "last"}) {
		got := make([]int, 0, len(calls))
		for _, s := range calls {
			got = append(got, len(s))
		}
		t.Fatalf("unexpected split or loss; Eval sizes %v", got)
	}
}

func TestCollabBadgeLimits(t *testing.T) {
	const addr = "https://ssl.pstatic.net/role.png"
	input := []collabProfileBadge{{URL: "https://example.org/bad.png"}, {URL: addr, Label: strings.Repeat("a", 241)}}
	for i := 0; i < 8; i++ {
		input = append(input, collabProfileBadge{URL: addr, Label: fmt.Sprint(i)})
	}
	got := cleanCollabBadges(input)
	if len(got) != 7 || got[0].URL != addr || got[0].Label != "" || got[6].Label != "5" {
		t.Fatalf("unexpected sanitized badges: %+v", got)
	}
	if !slices.Equal(cleanCollabBadges(got), got) {
		t.Fatal("revalidating admitted badges changed them")
	}
}

func TestCollabViewerIdentityPresentation(t *testing.T) {
	const root = "https://ssl.pstatic.net/static/nng/glive/icon/"
	const profile = `{"nickname":"tester","badge":{"imageUrl":"ROOTrole.png"},"streamingProperty":{"nicknameColor":{"colorCode":"SG001"},"realTimeDonationRanking":{"badge":{"imageUrl":"ROOTgold.png"}},"subscription":{"badge":{"imageUrl":"ROOTsub.png"}}},"viewerBadges":[{"activatedV2":true,"order":1,"badge":{"scope":"GLOBAL","imageUrl":"ROOTglobal.png"}},{"activatedV2":true,"order":2,"badge":{"scope":"CHANNEL","imageUrl":"ROOTchannel2.png"}},{"activatedV2":false,"order":0,"badge":{"scope":"CHANNEL","imageUrl":"ROOThidden.png"}},{"activatedV2":true,"order":1,"badge":{"scope":"CHANNEL","imageUrl":"ROOTchannel1.png"}},{"activatedV2":true,"order":0,"badge":{"scope":"CHANNEL","imageUrl":"https://example.org/no.png"}}]}`
	ch := strings.Repeat("a", 32)
	for _, history := range []bool{false, true} {
		msg := map[string]any{"msg": "hello", "msgTypeCode": 1, "msgStatusType": "NORMAL", "profile": json.RawMessage(strings.ReplaceAll(profile, "ROOT", root))}
		var body any = []any{msg}
		if history {
			msg = map[string]any{"content": "hello", "messageTypeCode": 1, "messageStatusType": "NORMAL", "profile": strings.ReplaceAll(profile, "ROOT", root)}
			body = map[string]any{"messageList": []any{msg}}
		}
		raw, _ := json.Marshal(body)
		rows, err := decodePublicViewerRows(ch, "room_1", raw, history)
		if err != nil || len(rows) != 1 {
			t.Fatalf("history=%v rows=%+v err=%v", history, rows, err)
		}
		var b publicCollabBuffer
		cfg, _ := json.Marshal(map[string]any{"enabled": true, "channels": []map[string]any{{"id": ch, "mine": true}}})
		now := time.Now()
		b.configure(now, "qa", cfg)
		b.acceptViewer(now, rows)
		req, _ := json.Marshal(collabViewRequest{Page: b.pageToken, Rev: 1, Layout: "A"})
		pkt := b.view.request(&b, string(req))
		if pkt == nil || len(pkt.Rows) != 1 {
			t.Fatal("row disappeared")
		}
		r := pkt.Rows[0]
		var got []string
		for _, badge := range r.Badges {
			got = append(got, strings.TrimPrefix(badge.URL, root))
		}
		if !slices.Equal(got, []string{"role.png", "gold.png", "sub.png", "channel1.png", "channel2.png", "global.png"}) || r.Color != "rgb(243,230,89)" || r.GradientEnd != "#FE7A86" {
			t.Fatalf("wrong badges/paint %+v", r)
		}
	}
	for _, code := range []string{"000000", "SS001", "101020"} {
		var p viewerDisplayProfile
		p.StreamingProperty.NicknameColor.ColorCode = code
		start, end, bg := collabNicknamePaint(p.nicknamePaint("room_1"))
		if start != "rgb(255,255,255)" || end != "" || bg != "#000000" {
			t.Fatal(code, start, end, bg)
		}
	}
	var p viewerDisplayProfile
	p.StreamingProperty.NicknameColor.ColorCode = "CD001"
	if a, b, c := collabNicknamePaint(p.nicknamePaint("room_1")); a != "rgb(238,160,93)" || b != "" || c != "transparent" {
		t.Fatal(a, b, c)
	}
	var old viewerDisplayProfile
	if err := json.Unmarshal([]byte(`{"activityBadges":[{"activated":false,"imageUrl":"https://ssl.pstatic.net/off.png"},{"activated":true,"imageUrl":"https://ssl.pstatic.net/on.png"}]}`), &old); err != nil {
		t.Fatal(err)
	}
	if b := old.displayBadges(); len(b) != 1 || !strings.HasSuffix(b[0].URL, "/on.png") {
		t.Fatal(b)
	}
	for _, tc := range []struct {
		raw string
		on  bool
	}{{"{}", true}, {`{"showBadges":false}`, false}, {`{"showBadges":true}`, true}} {
		s, ok := DecodeCollabSettings(strings.NewReader(tc.raw))
		if !ok || s.ShowBadges != tc.on {
			t.Fatal(tc)
		}
		if MakePublicCollabView(s, CollabRoster{}).ShowBadges != tc.on {
			t.Fatal("view lost setting")
		}
		path := t.TempDir() + "/settings.json"
		if err := SaveCollabSettings(path, s); err != nil {
			t.Fatal(err)
		}
		if LoadCollabSettings(path).ShowBadges != tc.on {
			t.Fatal("badge setting lost after reload")
		}
	}
}

// The live service sends CC000, not an RGB color, for a default pick.
// Use anonymized profile IDs; the outputs below are from the original dark renderer.
func TestPublicViewerDefaultNicknameByChatRoom(t *testing.T) {
	const room = "N2wTlQ"
	const prefix = "aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	profile := func(suffix, code string) string {
		return fmt.Sprintf(`{"nickname":"fixture","userIdHash":%q,"userRoleCode":"common_user","streamingProperty":{"nicknameColor":{"colorCode":%q}}}`, prefix+suffix, code)
	}
	for _, tc := range []struct{ room, suffix, code, want string }{
		{room, "000b", "CC000", "rgb(171,211,115)"}, {room, "003f", "CC000", "rgb(230,109,95)"},
		{room, "000d", "CC000", "rgb(238,160,93)"}, {room, "009f", "CC000", "rgb(214,108,180)"},
		{room, "000d", "", "rgb(238,160,93)"}, {room, "000d", "unknown", "rgb(238,160,93)"},
		{"N2wTlR", "000d", "CC000", "rgb(234,163,95)"}, {room, "000d", "CC009", "rgb(169,131,231)"},
	} {
		for _, history := range []bool{false, true} {
			msg := map[string]any{"msg": "fixture", "msgTypeCode": 1, "msgStatusType": "NORMAL", "profile": profile(tc.suffix, tc.code)}
			var payload any = []any{msg}
			if history {
				payload = map[string]any{"messageList": []any{map[string]any{"content": "fixture", "messageTypeCode": 1, "messageStatusType": "NORMAL", "profile": profile(tc.suffix, tc.code)}}}
			}
			raw, _ := json.Marshal(payload)
			rows, err := decodePublicViewerRows(strings.Repeat("f", 32), tc.room, raw, history)
			if err != nil || len(rows) != 1 || rows[0].Color != tc.want {
				t.Fatalf("history=%t room=%s code=%s got=%+v err=%v", history, tc.room, tc.code, rows, err)
			}
		}
	}
}

func TestCollabEmojisPropagateToView(t *testing.T) {
	var b publicCollabBuffer
	ch := strings.Repeat("a", 32)
	now := time.Now()
	cfg, _ := json.Marshal(map[string]any{"enabled": true, "channels": []map[string]any{{"id": ch, "mine": true}}})
	b.configure(now, "qa", cfg)
	b.acceptViewer(now, []publicCollabRow{{
		Channel: ch,
		Nick:    "tester",
		Text:    "hello {:sub_1:}",
		Emojis: map[string]string{
			"sub_1": "https://ssl.pstatic.net/static/nng/glive/icon/sub_1.png",
			"bad":   "https://evil.example/bad.png",
		},
	}})
	req, _ := json.Marshal(collabViewRequest{Page: b.pageToken, Rev: 1, Layout: "A"})
	pkt := b.view.request(&b, string(req))
	if pkt == nil || len(pkt.Rows) != 1 {
		t.Fatalf("expected 1 painted row, got %+v", pkt)
	}
	if len(pkt.Rows[0].Emojis) != 1 || pkt.Rows[0].Emojis["sub_1"] != "https://ssl.pstatic.net/static/nng/glive/icon/sub_1.png" {
		t.Fatalf("unexpected view emojis: %+v", pkt.Rows[0].Emojis)
	}
}

func TestCollabSettingsScaleValidation(t *testing.T) {
	s, ok := DecodeCollabSettings(strings.NewReader(`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"colors":{},"labelPlacement":"inline","lifetime":0}`))
	if !ok || s.Scale != 100 {
		t.Fatalf("missing scale should default to 100: ok=%v scale=%d", ok, s.Scale)
	}
	for _, valid := range []int{80, 100, 170} {
		raw := fmt.Sprintf(`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":%d,"colors":{},"labelPlacement":"inline","lifetime":0}`, valid)
		got, ok := DecodeCollabSettings(strings.NewReader(raw))
		if !ok || got.Scale != valid {
			t.Fatalf("scale %d rejected: ok=%v got=%d", valid, ok, got.Scale)
		}
		if view := MakePublicCollabView(got, CollabRoster{}); view.Scale != valid {
			t.Fatalf("MakePublicCollabView dropped scale: got %d want %d", view.Scale, valid)
		}
	}
	for _, invalid := range []int{79, 171} {
		raw := fmt.Sprintf(`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":%d,"colors":{},"labelPlacement":"inline","lifetime":0}`, invalid)
		if _, ok := DecodeCollabSettings(strings.NewReader(raw)); ok {
			t.Fatalf("invalid scale %d must be rejected", invalid)
		}
	}
	if s.TextColor != "#edf2f4" || s.TextOutlineColor != "#05080a" || s.TextOpacity != 0 || s.TextOutlineOpacity != 0 || s.OutlineOpacity != 0 {
		t.Fatalf("unexpected default text/outline settings: color=%q outColor=%q textOp=%d textOutOp=%d outlineOp=%d", s.TextColor, s.TextOutlineColor, s.TextOpacity, s.TextOutlineOpacity, s.OutlineOpacity)
	}
	if s.TextOutlineWidth == nil || *s.TextOutlineWidth != 2 {
		t.Fatalf("unexpected default textOutlineWidth: %v", s.TextOutlineWidth)
	}
	colored, ok := DecodeCollabSettings(strings.NewReader(`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":100,"textColor":"#FFE066","textOutlineColor":"#112233","textOutlineWidth":1.5,"textOpacity":25,"textOutlineOpacity":40,"outlineOpacity":60,"colors":{},"labelPlacement":"inline","lifetime":0}`))
	if !ok || colored.TextColor != "#ffe066" || colored.TextOutlineColor != "#112233" || colored.TextOutlineWidth == nil || *colored.TextOutlineWidth != 1.5 || colored.TextOpacity != 25 || colored.TextOutlineOpacity != 40 || colored.OutlineOpacity != 60 {
		t.Fatalf("custom text/outline settings failed: ok=%v color=%q outColor=%q width=%v textOp=%d textOutOp=%d outlineOp=%d", ok, colored.TextColor, colored.TextOutlineColor, colored.TextOutlineWidth, colored.TextOpacity, colored.TextOutlineOpacity, colored.OutlineOpacity)
	}
	if view := MakePublicCollabView(colored, CollabRoster{}); view.TextColor != "#ffe066" || view.TextOutlineColor != "#112233" || view.TextOutlineWidth != 1.5 || view.TextOpacity != 25 || view.TextOutlineOpacity != 40 || view.OutlineOpacity != 60 {
		t.Fatalf("MakePublicCollabView dropped text/outline settings: color=%q outColor=%q width=%v textOp=%d textOutOp=%d outlineOp=%d", view.TextColor, view.TextOutlineColor, view.TextOutlineWidth, view.TextOpacity, view.TextOutlineOpacity, view.OutlineOpacity)
	}
	for _, invalid := range []string{
		`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":100,"textColor":"red","colors":{},"labelPlacement":"inline","lifetime":0}`,
		`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":100,"textOutlineColor":"blue","colors":{},"labelPlacement":"inline","lifetime":0}`,
		`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":100,"textOutlineWidth":4.5,"colors":{},"labelPlacement":"inline","lifetime":0}`,
		`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":100,"textOutlineWidth":-0.5,"colors":{},"labelPlacement":"inline","lifetime":0}`,
		`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":100,"textOpacity":101,"colors":{},"labelPlacement":"inline","lifetime":0}`,
		`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":100,"textOutlineOpacity":101,"colors":{},"labelPlacement":"inline","lifetime":0}`,
		`{"layout":"A","auto":true,"manual":[],"box":18,"whole":100,"scale":100,"outlineOpacity":-1,"colors":{},"labelPlacement":"inline","lifetime":0}`,
	} {
		if _, ok := DecodeCollabSettings(strings.NewReader(invalid)); ok {
			t.Fatalf("invalid setting must be rejected: %s", invalid)
		}
	}
}

func TestCollabPartyExcludeAndRestore(t *testing.T) {
	own := CollabChannel{ID: strings.Repeat("a", 32)}
	one := CollabChannel{ID: strings.Repeat("b", 32)}
	two := CollabChannel{ID: strings.Repeat("c", 32)}
	r := CollabRoster{Own: &own, Party: []CollabChannel{one, two}, PartyKey: "A"}
	s := DefaultCollabSettings()
	s.Exclusion = &CollabExclusion{Party: "A", IDs: []string{one.ID, one.ID}}
	path := t.TempDir() + "/settings.json"
	if err := SaveCollabSettings(path, s); err != nil {
		t.Fatal(err)
	}
	s = LoadCollabSettings(path)
	if s.Exclusion == nil || len(s.Exclusion.IDs) != 1 {
		t.Fatal("lost exclusion")
	}
	plan := PlanCollabChannels(s, r)
	if plan.Active != 2 || plan.Waiting != 0 || plan.Rows[1].Kind != "excluded" || plan.Rows[2].Slot != 1 {
		t.Fatal(plan)
	}
	if got := MakePublicCollabView(s, r).Channels; len(got) != 2 || got[1].ID != two.ID {
		t.Fatal(got)
	}
	s.Manual = []CollabChannel{one}
	if got := MakePublicCollabView(s, r).Channels; len(got) != 3 || got[1].ID != one.ID {
		t.Fatal(got)
	}
	s.Manual = nil
	r.PartyKey = "B"
	if len(MakePublicCollabView(s, r).Channels) != 3 {
		t.Fatal("exclusion crossed party boundary")
	}
	s.Auto = false
	if err := SaveCollabSettings(path, s); err != nil {
		t.Fatal(err)
	}
	s = LoadCollabSettings(path)
	s.Auto = true
	r.PartyKey = "A"
	if len(MakePublicCollabView(s, r).Channels) != 3 {
		t.Fatal("auto re-enabled with exclusions")
	}
}

func TestCollabExcludedPageAndCapacity(t *testing.T) {
	r := CollabRoster{Own: &CollabChannel{ID: strings.Repeat("a", 32)}, PartyKey: "p"}
	s := DefaultCollabSettings()
	for i := 0; i < 190; i++ {
		s.Manual = append(s.Manual, CollabChannel{ID: fmt.Sprintf("%032x", i)})
	}
	for i := 190; i < 201; i++ {
		r.Party = append(r.Party, CollabChannel{ID: fmt.Sprintf("%032x", i), Name: fmt.Sprint(i)})
	}
	p := PlanCollabChannels(s, r).PartyPage(1)
	if p.Waiting != 2 || p.Displaced != "198" || p.Pages != 2 || len(p.Rows) != 192 {
		t.Fatal(p.Waiting, p.Displaced, p.Pages, len(p.Rows))
	}
	s.Exclusion = &CollabExclusion{Party: "p", IDs: []string{r.Party[0].ID}}
	p = PlanCollabChannels(s, r).PartyPage(1)
	if p.Waiting != 1 || p.Page != 0 || p.Pages != 1 || p.Displaced != "199" {
		t.Fatal(p.Waiting, p.Displaced, p.Pages)
	}
}

func TestCollabPendingCountsVisibleRooms(t *testing.T) {
	var b publicCollabBuffer
	x, y := strings.Repeat("a", 32), strings.Repeat("b", 32)
	now := time.Now()
	cfg, _ := json.Marshal(map[string]any{"enabled": true, "channels": []map[string]any{{"id": x, "mine": true}, {"id": y}}})
	b.configure(now, "qa", cfg)
	show := func(rev uint64, filter string) int {
		req, _ := json.Marshal(collabViewRequest{Page: b.pageToken, Rev: rev, Layout: "A", Filter: filter, Paused: true})
		pkt := b.view.request(&b, string(req))
		if pkt == nil {
			t.Fatal("view request rejected")
		}
		return pkt.Pending
	}
	show(1, x)
	d := b.acceptViewer(now, []publicCollabRow{{Channel: y, Nick: "y", Text: "hello"}})
	b.view.update(&b, d)
	if b.view.pendingCount() != 0 || show(2, y) != 1 || show(3, x) != 0 {
		t.Fatal("pending count ignored active channel filter")
	}
}
