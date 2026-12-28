package core

import (
	"bytes"
	"container/list"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed collab_chat_public.js
var publicCollabScript string

const publicCollabReadyMsg = 0x8000 + 106

const CollabRendererPath = "/collab-chat/renderer"
const CollabRendererHTML = `<!doctype html><html lang="ko"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>합방 채팅</title></head><body></body></html>`

func publicCollabRendererURL(port int) string {
	if !ValidDockPort(port) {
		return ""
	}
	return "http://127.0.0.1:" + strconv.Itoa(port) + CollabRendererPath
}

var publicCollabClient = &http.Client{
	Timeout:       6 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func fetchPublicCollabView(ctx context.Context, setting string) ([]byte, uint64) {
	port, err := strconv.Atoi(os.Getenv("CHZZK_DOCK_PORT"))
	if err != nil || !ValidDockPort(port) {
		return nil, 0
	}
	method, path := http.MethodGet, "/collab-chat/public-view"
	if setting != "" {
		method = http.MethodPut
		switch setting {
		case "badges:on":
			path += "?showBadges=true"
		case "badges:off":
			path += "?showBadges=false"
		default:
			path += "?layout=" + url.QueryEscape(setting)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:"+strconv.Itoa(port)+path, nil)
	if err != nil {
		return nil, 0
	}
	req.Header.Set("X-Requested-With", "ChzzkDock")
	if viewerChildToken != "" {
		req.Header.Set(CollabViewerTokenHeader, viewerChildToken)
	}
	res, err := publicCollabClient.Do(req)
	if err != nil {
		return nil, 0
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, 0
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, collabMaxConfigBytes+1))
	if err != nil || len(raw) > collabMaxConfigBytes || !json.Valid(raw) {
		return nil, 0
	}
	notice, _ := strconv.ParseUint(res.Header.Get(CollabRosterNoticeHeader), 10, 64)
	return raw, notice
}

const (
	collabPerChannel     = 300
	collabHistoryBudget  = collabMaxChannels * collabPerChannel
	collabMaxChannels    = 200
	collabMaxConfigBytes = 256 << 10
	collabMaxBatch       = 64
	collabMaxEventBytes  = 64 << 10
)

var collabChannelID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var collabNicknameColor = regexp.MustCompile(`^(?:rgba?\([\d\s.,/%]+\))?$`)
var collabEmojiToken = regexp.MustCompile(`\{:([A-Za-z0-9_-]{1,64}):\}`)

func safeCollabEmojiURL(raw string) string {
	if len(raw) == 0 || len(raw) > 512 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if !strings.HasSuffix(host, ".pstatic.net") && !strings.HasSuffix(host, ".naver.net") {
		return ""
	}
	return u.String()
}

func sanitizeCollabEmojis(text string, raw map[string]string) map[string]string {
	if len(raw) == 0 || !strings.Contains(text, "{:") {
		return nil
	}
	matches := collabEmojiToken.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	var out map[string]string
	for _, m := range matches {
		key := m[1]
		if _, exists := out[key]; exists {
			continue
		}
		if len(out) >= 30 {
			break
		}
		if img := safeCollabEmojiURL(raw[key]); img != "" {
			if out == nil {
				out = make(map[string]string)
			}
			out[key] = img
		}
	}
	return out
}

func collabRowEqual(a, b publicCollabRow) bool {
	return a.viewerAuthor == b.viewerAuthor &&
		a.ID == b.ID &&
		a.Channel == b.Channel &&
		a.Nick == b.Nick &&
		a.Text == b.Text &&
		a.Color == b.Color && a.GradientEnd == b.GradientEnd && a.Highlight == b.Highlight && slices.Equal(a.Badges, b.Badges) &&
		a.History == b.History &&
		a.SentAt == b.SentAt &&
		a.OrderAt == b.OrderAt &&
		maps.Equal(a.Emojis, b.Emojis)
}

// publicCollabBuffer belongs to one Windows reader window and is accessed serially
// on its UI thread. It has no disk, logging, network, or global chat state.
type publicCollabBuffer struct {
	owner             string
	accountGeneration uint64
	page              string
	revision          uint64
	pageToken         string
	lastConfigRaw     []byte // only validated input for this document and owner
	lastConfigWire    []byte // immutable, includes the current page token
	lifetime          time.Duration
	lastID            uint64
	roster            []string
	all               list.List // chronological display order
	painted           list.List // first render order; queued rows have no expiry yet
	rooms             map[string]*collabRoom
	byID              map[uint64]*publicCollabEntry
	view              collabView                 // per-document visible-page session; released with the buffer
	before            map[uint64]publicCollabRow // pre-batch visibility; zero ID means absent
}

// Keep the initial snapshot separate from the rolling live/paused limit.
type collabRoom struct {
	history, live list.List
	rank          int // approved roster order, shared with the renderer's pane layout
	tint          string
}

type publicCollabRow struct {
	viewerAuthor string               // optional observed source identity; never rendered or persisted
	ID           uint64               `json:"id"`
	Channel      string               `json:"channel"`
	Nick         string               `json:"nick"`
	Text         string               `json:"text"`
	Color        string               `json:"color,omitempty"`
	GradientEnd  string               `json:"gradientEnd,omitempty"`
	Highlight    string               `json:"highlight,omitempty"`
	Badges       []collabProfileBadge `json:"badges,omitempty"`
	Emojis       map[string]string    `json:"emojis,omitempty"`
	History      bool                 `json:"history,omitempty"`
	SentAt       int64                `json:"sentAt,omitempty"` // observed source time; absent if unavailable
	OrderAt      int64                `json:"orderAt"`          // assigned by this buffer, not the bridge
}

type publicCollabEntry struct {
	publicCollabRow
	shownAt time.Time
	receipt *list.Element
	order   *list.Element
	room    *list.Element
	queue   *list.List
}

type publicCollabEvent struct {
	AfterID uint64 `json:"afterId,omitempty"`
	publicCollabRow
	Remove  bool `json:"remove,omitempty"`
	Painted bool `json:"painted,omitempty"`
	Held    bool `json:"held,omitempty"`
}

type publicCollabDelta struct {
	Page   string            `json:"page"`
	Rows   []publicCollabRow `json:"rows,omitempty"`
	Remove []uint64          `json:"remove,omitempty"`
	Reset  bool              `json:"reset,omitempty"`
	View   *collabViewPacket `json:"view,omitempty"`
}

func (d publicCollabDelta) changed() bool {
	return d.View != nil || d.Reset || len(d.Rows) > 0 || len(d.Remove) > 0
}

func (b *publicCollabBuffer) configure(now time.Time, page string, raw []byte) ([]byte, publicCollabDelta) {
	if page != "" && page == b.page && b.lastConfigWire != nil && bytes.Equal(raw, b.lastConfigRaw) {
		// A same-layout PUT must still acknowledge; expiry/feed changes are independent.
		b.trimExpired(now)
		return b.lastConfigWire, b.project(false)
	}
	var pref struct {
		AccountGeneration uint64 `json:"accountGeneration"`
		Enabled           bool   `json:"enabled"`
		Lifetime          *int   `json:"lifetime"`
		Channels          []struct {
			ID    string `json:"id"`
			Mine  bool   `json:"mine"`
			Color string `json:"color"`
		} `json:"channels"`
	}
	if page == "" || len(raw) > collabMaxConfigBytes || json.Unmarshal(raw, &pref) != nil || len(pref.Channels) > collabMaxChannels {
		return nil, publicCollabDelta{}
	}
	roomIDs := make(map[string]bool, len(pref.Channels))
	owner := ""
	if pref.Enabled {
		for _, c := range pref.Channels {
			if !collabChannelID.MatchString(c.ID) || roomIDs[c.ID] || (c.Mine && owner != "") {
				return nil, publicCollabDelta{}
			}
			roomIDs[c.ID] = true
			if c.Mine {
				owner = c.ID
			}
		}
	}
	if owner == "" {
		clear(roomIDs)
	}
	life := time.Duration(0)
	if pref.Lifetime != nil {
		s := *pref.Lifetime
		if s == 0 {
			life = 0
		} else if s >= 5 && s <= 600 {
			life = time.Duration(s) * time.Second
		}
	}
	reset := b.page != page || b.owner != owner || b.accountGeneration != pref.AccountGeneration
	if reset {
		// Account changes rotate the document token too; stale in-flight batches
		// cannot be replayed into a new account with an overlapping guest channel.
		revision := b.revision + 1
		*b = publicCollabBuffer{page: page, owner: owner, accountGeneration: pref.AccountGeneration, revision: revision, pageToken: page + "-" + strconv.FormatUint(revision, 10),
			rooms: make(map[string]*collabRoom), byID: make(map[uint64]*publicCollabEntry)}
	}
	b.lifetime = life
	for id, room := range b.rooms {
		if !roomIDs[id] {
			b.trimRoom(&room.history, 0)
			b.trimRoom(&room.live, 0)
			delete(b.rooms, id)
		}
	}
	for id := range roomIDs {
		if b.rooms[id] == nil {
			b.rooms[id] = new(collabRoom)
		}
		b.trimRoom(&b.rooms[id].history, collabHistoryBudget/len(roomIDs))
	}
	b.roster = b.roster[:0]
	for _, c := range pref.Channels {
		if b.rooms[c.ID] != nil {
			b.roster = append(b.roster, c.ID)
		}
	}
	defaults := [...]string{"#60edbf", "#cca6ff", "#7ccaff", "#ffc189"}
	for i, c := range pref.Channels {
		if room := b.rooms[c.ID]; room != nil {
			room.rank, room.tint = i, defaults[i%len(defaults)]
			if len(c.Color) == 7 && c.Color[0] == '#' {
				if _, err := strconv.ParseUint(c.Color[1:], 16, 24); err == nil {
					room.tint = c.Color
				}
			}
		}
	}
	b.trimExpired(now)
	var output map[string]json.RawMessage
	_ = json.Unmarshal(raw, &output)
	if output == nil {
		return nil, publicCollabDelta{}
	}
	output["page"], _ = json.Marshal(b.pageToken)
	config, _ := json.Marshal(output)
	b.lastConfigRaw = bytes.Clone(raw)
	b.lastConfigWire = config
	return config, b.project(reset)
}

type publicCollabBatch struct {
	Page   string              `json:"page"`
	Events []publicCollabEvent `json:"events"`
}

func (b *publicCollabBuffer) parseBatch(page, raw string) []publicCollabEvent {
	if b.page == "" || b.page != page || b.owner == "" || len(raw) > collabMaxEventBytes {
		return nil
	}
	var batch publicCollabBatch
	if json.Unmarshal([]byte(raw), &batch) != nil || batch.Page != b.pageToken || len(batch.Events) == 0 || len(batch.Events) > collabMaxBatch {
		return nil
	}
	return batch.Events
}

// The renderer may acknowledge displayed rows, but may never submit message text.
func (b *publicCollabBuffer) acceptPaint(now time.Time, page, raw string) (bool, publicCollabDelta) {
	events := b.parseBatch(page, raw)
	painted := events[:0]
	for _, e := range events {
		if row := b.byID[e.ID]; e.Painted && !e.Remove && row != nil && row.Channel == e.Channel {
			painted = append(painted, e)
		}
	}
	return len(painted) > 0, b.acceptEvents(now, painted)
}

func (b *publicCollabBuffer) acceptViewer(now time.Time, rows []publicCollabRow) publicCollabDelta {
	n := b.lastID
	events := make([]publicCollabEvent, 0, len(rows))
	for _, row := range rows {
		n++
		row.ID = n
		events = append(events, publicCollabEvent{publicCollabRow: row, Held: b.view.paused})
	}
	return b.acceptEvents(now, events)
}

func (b *publicCollabBuffer) accept(now time.Time, page, raw string) publicCollabDelta {
	return b.acceptEvents(now, b.parseBatch(page, raw))
}

func (b *publicCollabBuffer) acceptEvents(now time.Time, events []publicCollabEvent) publicCollabDelta {
	if len(events) == 0 {
		return publicCollabDelta{}
	}
	b.trimExpired(now)
	maxSentAt := now.Add(time.Minute).UnixMilli()
	var replay collabReplayBatch
	for _, event := range events {
		room := b.rooms[event.Channel]
		if room == nil || event.ID == 0 || event.ID > (1<<53-1) {
			continue
		}
		// Only an absolute, credible service-era timestamp can be treated as source time.
		if event.SentAt < 1701388800000 || event.SentAt > maxSentAt {
			event.SentAt = 0
		}
		// Materialize pending rows before an operation that observes or mutates membership.
		// An undated row may anchor to an earlier row only while that row is retained.
		if len(replay.rows) > 0 && (!event.History || event.Held || event.Remove || event.Painted ||
			b.byID[event.ID] != nil || (event.SentAt == 0 && event.AfterID != 0 && replay.canTrim(b.byID[event.AfterID]))) {
			replay.flush(b)
		}
		entry := b.byID[event.ID]
		if entry != nil && entry.Channel != event.Channel {
			continue
		}
		if event.Painted {
			if entry != nil && entry.receipt == nil {
				entry.shownAt = now
				entry.receipt = b.painted.PushBack(entry)
			}
			continue
		}
		if event.Remove {
			if entry != nil {
				b.drop(entry)
			}
			continue
		}
		row := event.publicCollabRow
		row.Nick = strings.TrimSpace(row.Nick)
		row.Text = strings.TrimSpace(row.Text)
		if row.Nick == "" || row.Text == "" || utf8.RuneCountInString(row.Nick) > 100 || utf8.RuneCountInString(row.Text) > 2000 {
			continue
		}
		if len(row.Color) > 70 || !collabNicknameColor.MatchString(row.Color) {
			row.Color = ""
		}
		if !collabChatColor.MatchString(row.GradientEnd) {
			row.GradientEnd = ""
		}
		if !collabChatColor.MatchString(row.Highlight) {
			row.Highlight = ""
		}
		// The per-window input may cross an IPC boundary: admit only bounded public CDN images here too.
		row.Badges = cleanCollabBadges(row.Badges)
		row.Emojis = sanitizeCollabEmojis(row.Text, row.Emojis)
		if entry != nil {
			b.track(row.ID)
			row.History = entry.History
			if entry.SentAt == 0 && row.SentAt != 0 {
				// A late source clock moves the same row; don't renew its first-paint timer.
				b.all.Remove(entry.order)
				entry.queue.Remove(entry.room)
				row.OrderAt = row.SentAt
				entry.publicCollabRow = row
				entry.order = insertCollabOrdered(&b.all, entry)
				entry.room = insertCollabOrdered(entry.queue, entry)
			} else {
				row.SentAt, row.OrderAt = entry.SentAt, entry.OrderAt
				entry.publicCollabRow = row
			}
			continue
		}
		if row.ID <= b.lastID {
			continue // An expired, revoked, or evicted ID does not revive.
		}
		b.lastID = row.ID
		row.OrderAt = row.SentAt
		// An undated snapshot row follows the preceding dated row in this
		// channel. Never invent a source timestamp or trust a client sort key.
		if row.History && row.SentAt == 0 && event.AfterID != 0 {
			if prior := b.byID[event.AfterID]; prior != nil && prior.Channel == row.Channel {
				row.OrderAt = prior.SentAt
			}
		}
		if row.OrderAt == 0 && !row.History {
			row.OrderAt = now.UnixMilli()
		}
		q, limit := &room.live, collabPerChannel
		if row.History && !event.Held {
			q, limit = &room.history, collabHistoryBudget/len(b.rooms)
		}
		b.track(row.ID)
		entry = &publicCollabEntry{publicCollabRow: row, queue: q}
		b.byID[row.ID] = entry
		if row.History && !event.Held && len(events) > 1 {
			// Chronological rows can append in O(1) without starting a merge.
			tail := b.all.Back()
			if len(replay.rows) > 0 || (tail != nil && collabRowOlder(row, tail.Value.(*publicCollabEntry).publicCollabRow)) {
				replay.add(entry, limit)
				continue
			}
		}
		entry.order = insertCollabOrdered(&b.all, entry)
		entry.room = insertCollabOrdered(q, entry)
		b.trimRoom(q, limit)
	}
	replay.flush(b)
	return b.project(false)
}

// Only new snapshot rows are batched, for at most one bridge packet. IDs are
// admitted in original delivery order. Never delay a live row across packets.
type collabReplayBatch struct {
	rows  []*publicCollabEntry
	rooms map[*list.List]*collabReplayQueue
}

type collabReplayQueue struct {
	cursor       *list.Element
	added, limit int
}

func (r *collabReplayBatch) add(row *publicCollabEntry, limit int) {
	if r.rooms == nil {
		r.rooms = make(map[*list.List]*collabReplayQueue)
	}
	q := r.rooms[row.queue]
	if q == nil {
		q = &collabReplayQueue{cursor: row.queue.Back(), limit: limit}
		r.rooms[row.queue] = q
	}
	q.added++
	r.rows = append(r.rows, row)
}

func (r *collabReplayBatch) canTrim(anchor *publicCollabEntry) bool {
	if anchor == nil || anchor.SentAt == 0 {
		return false
	}
	q := r.rooms[anchor.queue]
	return q != nil && anchor.queue.Len()+q.added > q.limit
}

func (r *collabReplayBatch) flush(b *publicCollabBuffer) {
	if len(r.rows) == 0 {
		return
	}
	// Descending merge keeps tail-adjacent inserts cheap, and scans each older
	// element at most once in each list, including for an unsorted snapshot.
	sort.Slice(r.rows, func(i, j int) bool { return collabRowOlder(r.rows[j].publicCollabRow, r.rows[i].publicCollabRow) })
	cursor := b.all.Back()
	for _, row := range r.rows {
		row.order = mergeCollabRow(&b.all, &cursor, row)
		q := r.rooms[row.queue]
		row.room = mergeCollabRow(row.queue, &q.cursor, row)
	}
	// With no intermediate edits, keeping the newest K after a run is
	// equivalent to trimming after each insert.
	for list, q := range r.rooms {
		b.trimRoom(list, q.limit)
	}
	r.rows = r.rows[:0]
	clear(r.rooms)
}

func mergeCollabRow(l *list.List, cursor **list.Element, row *publicCollabEntry) *list.Element {
	for *cursor != nil && !collabRowOlder((*cursor).Value.(*publicCollabEntry).publicCollabRow, row.publicCollabRow) {
		*cursor = (*cursor).Prev()
	}
	if *cursor == nil {
		return l.PushFront(row)
	}
	return l.InsertAfter(row, *cursor)
}

// Normally appends in O(1); bounded initial replay may precede already received live chat.
func insertCollabOrdered(l *list.List, row *publicCollabEntry) *list.Element {
	for e := l.Back(); e != nil; e = e.Prev() {
		p := e.Value.(*publicCollabEntry)
		if p.OrderAt < row.OrderAt || (p.OrderAt == row.OrderAt && p.ID < row.ID) {
			return l.InsertAfter(row, e)
		}
	}
	return l.PushFront(row)
}

func (b *publicCollabBuffer) trimRoom(q *list.List, limit int) {
	for q.Len() > limit {
		b.drop(q.Front().Value.(*publicCollabEntry))
	}
}

func (b *publicCollabBuffer) drop(e *publicCollabEntry) {
	if e.receipt != nil {
		b.painted.Remove(e.receipt)
	}
	b.track(e.ID)
	delete(b.byID, e.ID)
	b.all.Remove(e.order)
	e.queue.Remove(e.room)
}

func (b *publicCollabBuffer) trimExpired(now time.Time) bool {
	changed := false
	if b.lifetime > 0 {
		for e := b.painted.Front(); e != nil; e = b.painted.Front() {
			row := e.Value.(*publicCollabEntry)
			if now.Sub(row.shownAt) < b.lifetime {
				break
			}
			b.drop(row)
			changed = true
		}
	}
	return changed
}

func (b *publicCollabBuffer) expire(now time.Time) publicCollabDelta {
	if !b.trimExpired(now) {
		return publicCollabDelta{}
	}
	return b.project(false)
}

func collabRowOlder(a, b publicCollabRow) bool {
	return a.OrderAt < b.OrderAt || (a.OrderAt == b.OrderAt && a.ID < b.ID)
}

func (b *publicCollabBuffer) track(id uint64) {
	if b.before == nil {
		b.before = make(map[uint64]publicCollabRow)
	}
	if _, exists := b.before[id]; !exists {
		var previous publicCollabRow
		if entry := b.byID[id]; entry != nil {
			previous = entry.publicCollabRow
		}
		b.before[id] = previous
	}
}

// Canonical mutations for the per-document view index. This internal delta is never sent directly to the renderer.
func (b *publicCollabBuffer) project(reset bool) publicCollabDelta {
	d := publicCollabDelta{Page: b.pageToken, Reset: reset}
	if reset {
		for e := b.all.Front(); e != nil; e = e.Next() {
			d.Rows = append(d.Rows, e.Value.(*publicCollabEntry).publicCollabRow)
		}
	} else {
		for id, old := range b.before {
			if entry := b.byID[id]; entry != nil {
				row := entry.publicCollabRow
				if !collabRowEqual(row, old) {
					d.Rows = append(d.Rows, row)
				}
			} else if old.ID != 0 {
				d.Remove = append(d.Remove, id)
			}
		}
		// Order exists in the pane index; the internal mutation set has no wire ordering contract.
	}
	clear(b.before)
	return d
}
