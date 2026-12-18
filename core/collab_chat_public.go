package core

import (
	"container/list"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed collab_chat_public.js
var publicCollabScript string

const publicCollabReadyMsg = 0x8000 + 106

var publicChatPath = regexp.MustCompile(`^/live/[a-fA-F0-9]{32}/chat/?$`)
var publicCollabClient = &http.Client{
	Timeout:       6 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func publicCollabSource(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host == "chzzk.naver.com" && u.User == nil && publicChatPath.MatchString(u.EscapedPath())
}

func fetchPublicCollabView(ctx context.Context, layout string) []byte {
	port, err := strconv.Atoi(os.Getenv("CHZZK_DOCK_PORT"))
	if err != nil || !ValidDockPort(port) {
		return nil
	}
	method, path := http.MethodGet, "/collab-chat/public-view"
	if layout != "" {
		method, path = http.MethodPut, path+"?layout="+url.QueryEscape(layout)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:"+strconv.Itoa(port)+path, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("X-Requested-With", "ChzzkDock")
	res, err := publicCollabClient.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, collabMaxConfigBytes+1))
	if err != nil || len(raw) > collabMaxConfigBytes || !json.Valid(raw) {
		return nil
	}
	return raw
}

const (
	collabPerChannel     = 300
	collabShownEach      = 250
	collabMaxChannels    = 200
	collabMaxConfigBytes = 256 << 10
	collabMaxBatch       = 64
	collabMaxEventBytes  = 64 << 10
)

var collabChannelID = regexp.MustCompile(`^[a-f0-9]{32}$`)
var collabNicknameColor = regexp.MustCompile(`^(?:rgba?\([\d\s.,/%]+\))?$`)

// publicCollabBuffer belongs to one Windows reader window and is accessed serially
// on its UI thread. It has no disk, logging, network, or global chat state.
type publicCollabBuffer struct {
	owner        string
	page         string
	revision     uint64
	pageToken    string
	lifetime     time.Duration
	lastID       uint64
	all          list.List // chronological display order
	painted      list.List // first render order; queued rows have no expiry yet
	held         int       // paused arrivals still waiting for their first render
	rooms        map[string]*list.List
	byID         map[uint64]*publicCollabEntry
	display      map[uint64]publicCollabRow
	firstVisible *list.Element
	before       map[uint64]publicCollabRow // pre-batch visibility; zero ID means absent
}

type publicCollabRow struct {
	ID      uint64 `json:"id"`
	Channel string `json:"channel"`
	Nick    string `json:"nick"`
	Text    string `json:"text"`
	Color   string `json:"color,omitempty"`
	History bool   `json:"history,omitempty"`
	SentAt  int64  `json:"sentAt,omitempty"` // observed source time; absent if unavailable
	OrderAt int64  `json:"orderAt"`          // assigned by this buffer, not the bridge
}

type publicCollabEntry struct {
	publicCollabRow
	shownAt time.Time
	held    bool
	receipt *list.Element
	order   *list.Element
	room    *list.Element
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
}

func (d publicCollabDelta) changed() bool {
	return d.Reset || len(d.Rows) > 0 || len(d.Remove) > 0
}

func (b *publicCollabBuffer) configure(now time.Time, page string, raw []byte) ([]byte, publicCollabDelta) {
	var pref struct {
		Enabled  bool `json:"enabled"`
		Lifetime *int `json:"lifetime"`
		Channels []struct {
			ID   string `json:"id"`
			Mine bool   `json:"mine"`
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
	life := 120 * time.Second
	if pref.Lifetime != nil {
		s := *pref.Lifetime
		if s == 0 {
			life = 0
		} else if s >= 5 && s <= 600 {
			life = time.Duration(s) * time.Second
		}
	}
	reset := b.page != page || b.owner != owner
	if reset {
		// Account changes rotate the document token too; stale in-flight batches
		// cannot be replayed into a new account with an overlapping guest channel.
		revision := b.revision + 1
		*b = publicCollabBuffer{page: page, owner: owner, revision: revision, pageToken: page + "-" + strconv.FormatUint(revision, 10),
			rooms: make(map[string]*list.List), byID: make(map[uint64]*publicCollabEntry)}
	}
	b.lifetime = life
	for id, room := range b.rooms {
		if !roomIDs[id] {
			for room.Len() > 0 {
				b.drop(room.Front().Value.(*publicCollabEntry))
			}
			delete(b.rooms, id)
		}
	}
	for id := range roomIDs {
		if b.rooms[id] == nil {
			b.rooms[id] = new(list.List)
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
	return config, b.project(reset)
}

func (b *publicCollabBuffer) accept(now time.Time, page, raw string) publicCollabDelta {
	if b.page == "" || b.page != page || b.owner == "" || len(raw) > collabMaxEventBytes {
		return publicCollabDelta{}
	}
	var batch struct {
		Page   string              `json:"page"`
		Events []publicCollabEvent `json:"events"`
	}
	if json.Unmarshal([]byte(raw), &batch) != nil || batch.Page != b.pageToken || len(batch.Events) == 0 || len(batch.Events) > collabMaxBatch {
		return publicCollabDelta{}
	}
	b.trimExpired(now)
	for _, event := range batch.Events {
		q := b.rooms[event.Channel]
		if q == nil || event.ID == 0 || event.ID > (1<<53-1) {
			continue
		}
		entry := b.byID[event.ID]
		if entry != nil && entry.Channel != event.Channel {
			continue
		}
		if event.Painted {
			if entry != nil && entry.receipt == nil {
				if _, visible := b.display[entry.ID]; visible {
					entry.shownAt = now
					entry.receipt = b.painted.PushBack(entry)
					if entry.held {
						entry.held = false
						b.held--
					}
				}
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
		if entry != nil {
			// Official moderation can replace a row, but it is still the same
			// original arrival and that never refreshes its retention timer.
			row.History, row.SentAt, row.OrderAt = entry.History, entry.SentAt, entry.OrderAt
			if _, visible := b.display[row.ID]; visible {
				b.track(row.ID)
				b.display[row.ID] = row
			}
			entry.publicCollabRow = row
			continue
		}
		if row.ID <= b.lastID {
			continue // An expired, revoked, or evicted ID does not revive.
		}
		b.lastID = row.ID
		// Only an absolute, credible service-era timestamp can be treated as source time.
		if row.SentAt < 1701388800000 || row.SentAt > now.Add(time.Minute).UnixMilli() {
			row.SentAt = 0
		}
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
		entry = &publicCollabEntry{publicCollabRow: row, held: event.Held}
		if entry.held {
			b.held++
		}
		entry.order = insertCollabOrdered(&b.all, entry)
		if b.firstVisible == nil || collabRowOlder(b.firstVisible.Value.(*publicCollabEntry).publicCollabRow, row) {
			b.show(entry.order)
		}
		entry.room = insertCollabOrdered(q, entry)
		b.byID[row.ID] = entry
		if q.Len() > collabPerChannel {
			b.drop(q.Front().Value.(*publicCollabEntry))
		}
	}
	return b.project(false)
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

func (b *publicCollabBuffer) drop(e *publicCollabEntry) {
	if e.receipt != nil {
		b.painted.Remove(e.receipt)
	}
	if e.held {
		b.held--
	}
	delete(b.byID, e.ID)
	if _, visible := b.display[e.ID]; visible {
		b.track(e.ID)
		if b.firstVisible == e.order {
			b.firstVisible = e.order.Next()
		}
		delete(b.display, e.ID)
	}
	b.all.Remove(e.order)
	b.rooms[e.Channel].Remove(e.room)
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
		b.before[id] = b.display[id]
	}
}

func (b *publicCollabBuffer) show(el *list.Element) {
	row := el.Value.(*publicCollabEntry).publicCollabRow
	b.track(row.ID)
	if b.display == nil {
		b.display = make(map[uint64]publicCollabRow)
	}
	b.display[row.ID] = row
	if b.firstVisible == nil || collabRowOlder(row, b.firstVisible.Value.(*publicCollabEntry).publicCollabRow) {
		b.firstVisible = el
	}
}

// The visible set is the newest contiguous suffix in chronological order.
// Rebalance its boundary only, not all 50,000 retained visible records on every batch.
func (b *publicCollabBuffer) project(reset bool) publicCollabDelta {
	// Keep queued messages available through resume, still bounded by each room’s 300 entries.
	limit := min(len(b.rooms)*collabShownEach+b.held, b.all.Len())
	for len(b.display) > limit {
		e := b.firstVisible
		row := e.Value.(*publicCollabEntry)
		b.track(row.ID)
		delete(b.display, row.ID)
		b.firstVisible = e.Next()
	}
	for len(b.display) < limit {
		e := b.all.Back()
		if b.firstVisible != nil {
			e = b.firstVisible.Prev()
		}
		b.show(e)
	}
	d := publicCollabDelta{Page: b.pageToken, Reset: reset}
	if reset {
		for e := b.firstVisible; e != nil; e = e.Next() {
			d.Rows = append(d.Rows, e.Value.(*publicCollabEntry).publicCollabRow)
		}
	} else {
		for id, old := range b.before {
			if row, visible := b.display[id]; visible {
				if row != old {
					d.Rows = append(d.Rows, row)
				}
			} else if old.ID != 0 {
				d.Remove = append(d.Remove, id)
			}
		}
		sort.Slice(d.Rows, func(i, j int) bool { return collabRowOlder(d.Rows[i], d.Rows[j]) })
	}
	clear(b.before)
	return d
}
