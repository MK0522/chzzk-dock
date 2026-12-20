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
