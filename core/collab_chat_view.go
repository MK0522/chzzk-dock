package core

import (
	"encoding/json"
	"slices"
	"sort"
)

// The embedded WebView holds the painted page only; the buffer owns row bodies.
// One window has one active projection. Panes are disjoint, so each indexed ID
// has just one rank node, even in the 200-channel layout.
type collabView struct {
	page                      string
	rev, seq, newest, pauseAt uint64
	paused, hidden            bool
	pending                   int
	layout, filter            string
	roster                    []string
	groups                    map[string]int
	panes                     []collabViewPane
	nodes                     map[uint64]*collabRank
	limit                     int
}

type collabViewRequest struct {
	Page    string `json:"page"`
	Rev     uint64 `json:"rev"`
	Layout  string `json:"layout"`
	Filter  string `json:"filter"`
	Paused  bool   `json:"paused"`
	PauseAt uint64 `json:"pauseAt"`
	Hidden  bool   `json:"hidden"`
	Fixed   bool   `json:"fixed"`
	EndID   uint64 `json:"endId"`
	Action  string `json:"action"`
	Pane    int    `json:"pane"`
}
type collabViewPacket struct {
	Rev     uint64                 `json:"rev"`
	Seq     uint64                 `json:"seq"`
	Reset   bool                   `json:"reset,omitempty"`
	Newest  uint64                 `json:"newest"`
	Pending int                    `json:"pending,omitempty"`
	Panes   []collabViewPanePacket `json:"panes,omitempty"`
	Rows    []collabViewRow        `json:"rows,omitempty"`
}
type collabViewPanePacket struct {
	DropFront   int       `json:"dropFront,omitempty"`
	Append      []uint64  `json:"append,omitempty"`
	Index       int       `json:"index"`
	IDs         *[]uint64 `json:"ids,omitempty"` // nil = unchanged; [] = clear pane
	Older       bool      `json:"older,omitempty"`
	Newer       bool      `json:"newer,omitempty"`
	Anchored    bool      `json:"anchored,omitempty"`
	FirstUnread uint64    `json:"firstUnread,omitempty"`
}

// The renderer already owns the ordered roster. Scope the short room index
// to the current document/view revision; no redundant 32-character channel ID,
// source clock or history flag crosses the bridge on each painted row.
type collabViewRow struct {
	ID          uint64               `json:"id"`
	Room        int                  `json:"room"`
	Nick        string               `json:"nick"`
	Text        string               `json:"text"`
	Color       string               `json:"color,omitempty"`
	GradientEnd string               `json:"gradientEnd,omitempty"`
	Badges      []collabProfileBadge `json:"badges,omitempty"`
	Emojis      map[string]string    `json:"emojis,omitempty"`
	OrderAt     int64                `json:"orderAt"`
	Background  string               `json:"bg"`
	Shown       bool                 `json:"shown,omitempty"`
	Fresh       bool                 `json:"fresh,omitempty"`
}
type collabViewPane struct {
	retiredEnd             collabViewKey // covers a last-row removal racing a user scroll request
	tree                   *collabRank
	anchor                 collabViewKey
	ids                    []uint64
	older, newer, anchored bool
	firstUnread            uint64 // one-shot scroll target on resume
}
type collabViewKey struct {
	at int64
	id uint64
}

func (k collabViewKey) less(o collabViewKey) bool {
	return k.at < o.at || (k.at == o.at && k.id < o.id)
}

// Deterministically mixed ID priority keeps chronological arrivals from
// degenerating into a linked list. Subtree sizes index both the full view and
// the pause snapshot; unread flags are updated at pause transitions, never per
// frame and never by a full-history scan for an ordinary event.
type collabRank struct {
	key          collabViewKey
	priority     uint64
	pane         int
	left, right  *collabRank
	size, unread int
	held         bool
}

func collabPriority(id uint64) uint64 {
	x := id + 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}
func (n *collabRank) count(frozen bool) int {
	if n == nil {
		return 0
	}
	if frozen {
		return n.size - n.unread
	}
	return n.size
}
func (n *collabRank) pending() int {
	if n == nil {
		return 0
	}
	return n.unread
}
func (n *collabRank) fix() {
	n.size = 1 + n.left.count(false) + n.right.count(false)
	n.unread = n.left.pending() + n.right.pending()
	if n.held {
		n.unread++
	}
}
func joinCollabRanks(l, r *collabRank) *collabRank {
	if l == nil {
		return r
	}
	if r == nil {
		return l
	}
	if l.priority > r.priority {
		l.right = joinCollabRanks(l.right, r)
		l.fix()
		return l
	}
	r.left = joinCollabRanks(l, r.left)
	r.fix()
	return r
}
func addCollabRank(t, n *collabRank) *collabRank {
	if t == nil {
		n.fix()
		return n
	}
	if n.key.less(t.key) {
		t.left = addCollabRank(t.left, n)
		if a := t.left; a.priority > t.priority {
			t.left = a.right
			a.right = t
			t.fix()
			a.fix()
			return a
		}
	} else {
		t.right = addCollabRank(t.right, n)
		if a := t.right; a.priority > t.priority {
			t.right = a.left
			a.left = t
			t.fix()
			a.fix()
			return a
		}
	}
	t.fix()
	return t
}
func removeCollabRank(t *collabRank, k collabViewKey) *collabRank {
	if t == nil {
		return nil
	}
	if k == t.key {
		q := joinCollabRanks(t.left, t.right)
		t.left, t.right = nil, nil
		return q
	}
	if k.less(t.key) {
		t.left = removeCollabRank(t.left, k)
	} else {
		t.right = removeCollabRank(t.right, k)
	}
	t.fix()
	return t
}
func (n *collabRank) markPause(cut uint64, on bool) {
	if n == nil || (!on && n.unread == 0) {
		return
	}
	n.left.markPause(cut, on)
	n.right.markPause(cut, on)
	n.held = on && n.key.id > cut
	n.fix()
}

// Count through a stable (timestamp,ID) key, even if moderation removed the anchor.
func (n *collabRank) through(k collabViewKey, frozen bool) int {
	num := 0
	for n != nil {
		if k.less(n.key) {
			n = n.left
			continue
		}
		num += n.left.count(frozen)
		if !frozen || !n.held {
			num++
		}
		if n.key == k {
			break
		}
		n = n.right
	}
	return num
}
func (n *collabRank) at(i int, frozen bool) *collabRank {
	for n != nil {
		k := n.left.count(frozen)
		if i < k {
			n = n.left
			continue
		}
		i -= k
		if !frozen || !n.held {
			if i == 0 {
				return n
			}
			i--
		}
		n = n.right
	}
	return nil
}

// Emit only [lo,hi); irrelevant subtrees are skipped by rank.
func (n *collabRank) rows(lo, hi int, frozen bool, ids *[]uint64) {
	if n == nil || hi <= 0 || lo >= hi || lo >= n.count(frozen) {
		return
	}
	k := n.left.count(frozen)
	if lo < k {
		n.left.rows(lo, min(hi, k), frozen, ids)
	}
	if !frozen || !n.held {
		if lo <= k && k < hi {
			*ids = append(*ids, n.key.id)
		}
		k++
	}
	if hi > k {
		n.right.rows(lo-k, hi-k, frozen, ids)
	}
}
func (n *collabRank) firstPending() *collabRank {
	for n != nil && n.unread > 0 {
		if n.left.pending() > 0 {
			n = n.left
			continue
		}
		if n.held {
			return n
		}
		n = n.right
	}
	return nil
}

func (v *collabView) rebuild(b *publicCollabBuffer, roster []string, layout, filter string) {
	oldPanes, oldGroups := v.panes, v.groups
	keepAnchors := v.layout == layout && v.filter == filter
	v.roster, v.layout, v.filter = roster, layout, filter
	v.groups = make(map[string]int, len(roster))
	n := 1
	switch {
	case layout == "B" && b.owner != "":
		v.groups[b.owner] = 0
		if len(roster) > 1 {
			n = 2
		}
		for _, id := range roster {
			if id != b.owner && (filter == "" || filter == id) {
				v.groups[id] = 1
			}
		}
	case layout == "C" && len(roster) > 0:
		n = 0
		for _, id := range roster {
			if filter == "" || filter == id {
				v.groups[id] = n
				n++
			}
		}
	default:
		for _, id := range roster {
			if filter == "" || filter == id {
				v.groups[id] = 0
			}
		}
	}
	v.panes = make([]collabViewPane, max(1, n))
	if keepAnchors {
		// Only anchors carry across a roster update; rows are projected from the
		// new membership. Split panes follow channel IDs, not slot numbers.
		if layout == "C" {
			for id, dst := range v.groups {
				if src, exists := oldGroups[id]; exists {
					v.panes[dst].anchor, v.panes[dst].retiredEnd = oldPanes[src].anchor, oldPanes[src].retiredEnd
				}
			}
		} else {
			for i := range min(len(v.panes), len(oldPanes)) {
				v.panes[i].anchor, v.panes[i].retiredEnd = oldPanes[i].anchor, oldPanes[i].retiredEnd
			}
		}
	}
	v.limit = max(2, min(200, 400/len(v.panes)))
	v.nodes = make(map[uint64]*collabRank)
	// b.all is sorted already. Build each pane's Cartesian tree along its
	// right spine: every node is pushed and popped at most once (linear build).
	spines := make([][]*collabRank, len(v.panes))
	for e := b.all.Front(); e != nil; e = e.Next() {
		r := e.Value.(*publicCollabEntry)
		i, ok := v.groups[r.Channel]
		if !ok {
			continue
		}
		node := &collabRank{key: collabViewKey{r.OrderAt, r.ID}, priority: collabPriority(r.ID), pane: i, held: v.paused && r.ID > v.pauseAt}
		v.nodes[r.ID] = node
		stack := spines[i]
		for len(stack) > 0 && stack[len(stack)-1].priority < node.priority {
			q := stack[len(stack)-1]
			q.fix()
			node.left = q
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			stack[len(stack)-1].right = node
		}
		spines[i] = append(stack, node)
	}
	for i, stack := range spines {
		if len(stack) > 0 {
			for j := len(stack) - 1; j >= 0; j-- {
				stack[j].fix()
			}
			v.panes[i].tree = stack[0]
		}
	}
}
func (v *collabView) put(row publicCollabRow) {
	idx, ok := v.groups[row.Channel]
	if !ok {
		return
	}
	k := collabViewKey{row.OrderAt, row.ID}
	n := v.nodes[row.ID]
	if n != nil {
		if n.key == k && n.pane == idx {
			return
		}
		old := &v.panes[n.pane]
		old.tree = removeCollabRank(old.tree, n.key)
		if old.anchor.id == row.ID {
			old.anchor = k
		}
	} else {
		n = &collabRank{priority: collabPriority(row.ID)}
		v.nodes[row.ID] = n
	}
	n.key, n.pane, n.held = k, idx, v.paused && row.ID > v.pauseAt
	v.panes[idx].tree = addCollabRank(v.panes[idx].tree, n)
}
func (p *collabViewPane) bounds(limit int, paused bool) (start, end, total int) {
	total = p.tree.count(paused)
	end = total
	if total == 0 {
		p.anchor = collabViewKey{}
	}
	if p.anchor.id != 0 {
		end = p.tree.through(p.anchor, paused)
		// All rows up to a retired anchor were removed; show the oldest remaining page.
		if end == 0 {
			end = min(limit, total)
		}
	}
	start = max(0, end-limit)
	return
}

func (v *collabView) request(b *publicCollabBuffer, raw string) *collabViewPacket {
	var q collabViewRequest
	if len(raw) > 4096 || json.Unmarshal([]byte(raw), &q) != nil || q.Page == "" || q.Page != b.pageToken ||
		q.Rev == 0 || q.Rev > 1<<53-1 || q.PauseAt > 1<<53-1 || q.EndID > 1<<53-1 ||
		(q.Layout != "A" && q.Layout != "B" && q.Layout != "C") || q.Pane < 0 || q.Pane >= collabMaxChannels {
		return nil
	}
	switch q.Action {
	case "", "resume", "older", "newer", "latest", "anchor":
	default:
		return nil
	}
	if v.page != q.Page {
		*v = collabView{page: q.Page}
	}
	if q.Rev <= v.rev {
		return nil
	}
	if q.Fixed {
		q.Paused = false
		q.Filter = ""
		q.Action = ""
	}
	if q.Filter != "" && (b.rooms[q.Filter] == nil || (q.Layout == "B" && q.Filter == b.owner)) {
		q.Filter = ""
	}
	roster := make([]string, 0, len(b.rooms))
	for id := range b.rooms {
		roster = append(roster, id)
	}
	sort.Slice(roster, func(i, j int) bool {
		a, c := b.rooms[roster[i]].rank, b.rooms[roster[j]].rank
		return a < c || a == c && roster[i] < roster[j]
	})
	if v.layout != q.Layout || v.filter != q.Filter || !slices.Equal(v.roster, roster) {
		v.rebuild(b, roster, q.Layout, q.Filter)
	}
	v.rev, v.seq, v.hidden, v.newest = q.Rev, 0, q.Hidden, b.lastID
	if q.Paused && (!v.paused || v.pauseAt != min(q.PauseAt, b.lastID)) {
		v.paused, v.pauseAt, v.pending = true, min(q.PauseAt, b.lastID), 0
		if v.pauseAt < b.lastID {
			for id := range b.byID {
				if id > v.pauseAt {
					v.pending++
				}
			}
		}
		// Normal pause is exactly at the latest seen ID, so nothing needs marking.
		for i := range v.panes {
			t := v.panes[i].tree
			if v.pauseAt < b.lastID || t.pending() > 0 {
				t.markPause(v.pauseAt, true)
			}
		}
	} else if !q.Paused && v.paused {
		for i := range v.panes {
			p := &v.panes[i]
			if first := p.tree.firstPending(); first != nil && p.anchor.id == 0 {
				p.firstUnread = first.key.id
				pos := p.tree.through(first.key, false) - 1
				end := pos + (v.limit+1)/2
				if end < p.tree.count(false) {
					p.anchor = p.tree.at(end-1, false).key
				}
			}
			p.tree.markPause(0, false)
		}
		v.paused, v.pending = false, 0
	}
	if q.Fixed {
		for i := range v.panes {
			v.panes[i].anchor = collabViewKey{}
			v.panes[i].firstUnread = 0
		}
	}
	if q.Pane < len(v.panes) {
		p := &v.panes[q.Pane]
		start, end, total := p.bounds(v.limit, v.paused)
		switch q.Action {
		case "anchor":
			if n := v.nodes[q.EndID]; n != nil && n.pane == q.Pane && (!v.paused || !n.held) {
				p.anchor = n.key
			} else if q.EndID != 0 && p.retiredEnd.id == q.EndID && (!v.paused || q.EndID <= v.pauseAt) {
				p.anchor = p.retiredEnd
			}
		case "older":
			if start > 0 {
				p.anchor = p.tree.at(start-1, v.paused).key
			}
		case "newer":
			if end+v.limit < total {
				p.anchor = p.tree.at(end+v.limit-1, v.paused).key
			} else {
				p.anchor = collabViewKey{}
			}
		case "latest":
			p.anchor = collabViewKey{}
		}
	}
	// Keep the browser's bounded shown/ack cache intact while hidden. A restore
	// request always carries a fresh revision and full authoritative visible page.
	if v.hidden {
		return nil
	}
	pkt := &collabViewPacket{Reset: true}
	for i := range v.panes {
		v.paint(b, i, true, nil, pkt)
	}
	return v.finish(pkt)
}

// Called after each committed buffer change, including one received while hidden.
// Normal events update only named IDs and the bounded pages of their active panes.
func (v *collabView) update(b *publicCollabBuffer, d publicCollabDelta) *collabViewPacket {
	if v.rev == 0 || v.page != b.pageToken || d.Page != v.page {
		return nil
	}
	if d.Reset { // A reset of this revision is rare; rebuild the index from source of truth.
		v.rebuild(b, v.roster, v.layout, v.filter)
		v.pending = 0
		if v.paused {
			for id := range b.byID {
				if id > v.pauseAt {
					v.pending++
				}
			}
		}
		v.newest = b.lastID
		if v.hidden {
			return nil
		}
		pkt := &collabViewPacket{Reset: true}
		for i := range v.panes {
			v.paint(b, i, true, nil, pkt)
		}
		return v.finish(pkt)
	}
	if len(d.Rows) == 0 && len(d.Remove) == 0 {
		return nil
	}
	dirty := make(map[int]bool)
	changed := make(map[uint64]bool, len(d.Rows))
	oldPending, oldNewest := v.pending, v.newest
	for _, id := range d.Remove {
		if n := v.nodes[id]; n != nil {
			p := &v.panes[n.pane]
			if len(p.ids) > 0 && p.ids[len(p.ids)-1] == id {
				p.retiredEnd = n.key
			}
			p.tree = removeCollabRank(p.tree, n.key)
			delete(v.nodes, id)
			if !v.paused || !n.held {
				dirty[n.pane] = true
			}
		}
		if v.paused && id > v.pauseAt && id <= oldNewest {
			v.pending--
		}
	}
	for _, row := range d.Rows {
		if v.paused && row.ID > v.pauseAt && row.ID > oldNewest {
			v.pending++
		}
		v.put(row)
		if n := v.nodes[row.ID]; n != nil && (!v.paused || !n.held) {
			dirty[n.pane] = true
			changed[row.ID] = true
		}
	}
	v.newest = b.lastID
	if v.hidden {
		return nil
	}
	pkt := new(collabViewPacket)
	for i := range dirty {
		v.paint(b, i, false, changed, pkt)
	}
	if len(pkt.Panes) == 0 && len(pkt.Rows) == 0 && oldPending == v.pending && oldNewest == v.newest {
		return nil
	}
	return v.finish(pkt)
}
func (v *collabView) finish(pkt *collabViewPacket) *collabViewPacket {
	v.seq++
	pkt.Seq, pkt.Rev, pkt.Newest, pkt.Pending = v.seq, v.rev, v.newest, v.pending
	return pkt
}
func (v *collabView) paint(b *publicCollabBuffer, i int, reset bool, changed map[uint64]bool, pkt *collabViewPacket) {
	p := &v.panes[i]
	start, end, total := p.bounds(v.limit, v.paused)
	ids := make([]uint64, 0, end-start)
	p.tree.rows(start, end, v.paused, &ids)
	older, newer, anchored := start > 0, end < total, p.anchor.id != 0
	orderChanged := !slices.Equal(ids, p.ids)
	state := collabViewPanePacket{Index: i, Older: older, Newer: newer, Anchored: anchored, FirstUnread: p.firstUnread}
	// The common live-tail slide transmits a count plus entering IDs, not a
	// 200-ID page on every single message. Sequence-checked snapshots repair gaps.
	overlap := -1
	if !reset && orderChanged && len(ids) > 0 {
		if drop := slices.Index(p.ids, ids[0]); drop >= 0 {
			k := len(p.ids) - drop
			if k <= len(ids) && slices.Equal(p.ids[drop:], ids[:k]) {
				overlap = k
				state.DropFront = drop
				state.Append = ids[k:]
			}
		}
	}
	if reset || (orderChanged && overlap < 0) {
		state.IDs = &ids
	}
	if reset || orderChanged || older != p.older || newer != p.newer || anchored != p.anchored || p.firstUnread != 0 {
		pkt.Panes = append(pkt.Panes, state)
	}
	// Both pages stay sorted. Membership is compared by ID: late source times
	// can move an existing ID through the page without causing duplicates.
	var old map[uint64]bool
	if !reset && orderChanged && overlap < 0 {
		old = make(map[uint64]bool, len(p.ids))
		for _, id := range p.ids {
			old[id] = true
		}
	}
	for pos, id := range ids {
		if !reset && !changed[id] && (!orderChanged || (overlap >= 0 && pos < overlap) || old[id]) {
			continue
		}
		e := b.byID[id]
		if e == nil {
			continue
		}
		room := b.rooms[e.Channel]
		if room == nil {
			continue
		}
		shown := !e.shownAt.IsZero()
		ink, end, bg := collabNicknamePaint(e.Color, e.GradientEnd, e.Highlight)
		pkt.Rows = append(pkt.Rows, collabViewRow{ID: e.ID, Room: room.rank, Nick: e.Nick, Text: e.Text, Color: ink, GradientEnd: end, Badges: e.Badges, Emojis: e.Emojis, OrderAt: e.OrderAt,
			Background: bg, Shown: shown, Fresh: !shown && !e.History})
	}
	p.ids, p.older, p.newer, p.anchored, p.firstUnread = ids, older, newer, anchored, 0
}
