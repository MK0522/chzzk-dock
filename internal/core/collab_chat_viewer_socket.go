package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/gorilla/websocket"
)

// Viewer protocol, not the developer API. All CHZZK chat transport lives in Go.
type publicViewerChat struct {
	// Only public room metadata may use the dock's established anonymous client.
	roomLookup                     func(context.Context, string, bool) (int, []byte, error)
	http                           *http.Client
	liveBase, statusBase, tokenURL string
	dial                           func(context.Context, string) (*websocket.Conn, error)
	socketDeadlines                viewerSocketDeadlines
}

type viewerSocketDeadlines struct {
	ack, history, idle time.Duration
}

type viewerHistoryState string

const (
	viewerHistoryPending viewerHistoryState = "pending"
	viewerHistoryLate    viewerHistoryState = "late"
	viewerHistoryEmpty   viewerHistoryState = "empty"
	viewerHistoryLoaded  viewerHistoryState = "loaded"
)

// Rows belong to the recipient after publication; history only describes this
// source's one initial request, not its transport state.
type viewerStreamUpdate struct {
	rows        []publicCollabRow
	history     viewerHistoryState
	historyOnly bool
}

var (
	// Both errors stop the stream. Only an access rejection clears existing rows.
	errViewerChatProtocol    = errors.New("invalid public viewer chat response")
	errViewerChatUnavailable = errors.New("public viewer chat unavailable")
	errViewerChatTransient   = errors.New("public viewer chat temporarily unavailable")
	errViewerChatOffline     = errors.New("public viewer chat channel offline")
	errViewerChatRateLimited = fmt.Errorf("%w: upstream rate limited", errViewerChatTransient)
)
var (
	viewerRoomID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	viewerAuthorID = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

func newPublicViewerChat() publicViewerChat {
	return publicViewerChat{
		http:       &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		liveBase:   "https://api.chzzk.naver.com/service/v3/channels/",
		statusBase: "https://api.chzzk.naver.com/polling/v2/channels/",
		tokenURL:   "https://comm-api.game.naver.com/nng_main/v1/chats/access-token",
		dial: func(ctx context.Context, room string) (*websocket.Conn, error) {
			shard := 0
			for _, ch := range room {
				shard += int(ch)
			}
			d := websocket.Dialer{HandshakeTimeout: 6 * time.Second, Proxy: http.ProxyFromEnvironment}
			conn, res, err := d.DialContext(ctx, fmt.Sprintf("wss://kr-ss%d.chat.naver.com/chat", shard%9+1), nil)
			if err != nil && res != nil && res.StatusCode != http.StatusSwitchingProtocols {
				if res.Body != nil {
					_ = res.Body.Close()
				}
				return nil, viewerHTTPError(ctx, res.StatusCode)
			}
			return conn, err
		},
	}
}

func viewerHTTPError(ctx context.Context, status int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch status {
	case http.StatusTooManyRequests:
		return errViewerChatRateLimited
	case http.StatusRequestTimeout, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return errViewerChatTransient
	case http.StatusUnauthorized, http.StatusForbidden:
		return errViewerChatUnavailable
	default:
		return errViewerChatProtocol
	}
}

func viewerTransportError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, errViewerChatTransient) {
		return err
	}
	if errors.Is(err, errViewerChatUnavailable) {
		return errViewerChatUnavailable
	}
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		switch closeErr.Code {
		// A normal transport close is not a moderation decision. Recheck room
		// status through the existing retry path without clearing prior rows.
		case websocket.CloseNormalClosure, websocket.CloseGoingAway, websocket.CloseAbnormalClosure, websocket.CloseInternalServerErr,
			websocket.CloseServiceRestart, websocket.CloseTryAgainLater:
			return errViewerChatTransient
		case websocket.ClosePolicyViolation:
			return errViewerChatUnavailable
		default:
			return errViewerChatProtocol
		}
	}
	var verification *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var certificate x509.CertificateInvalidError
	var record tls.RecordHeaderError
	if errors.As(err, &verification) || errors.As(err, &authority) || errors.As(err, &hostname) ||
		errors.As(err, &certificate) || errors.As(err, &record) {
		return errViewerChatProtocol
	}
	var opErr *net.OpError
	var dnsErr *net.DNSError
	var timedOut interface{ Timeout() bool }
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, net.ErrClosed) || errors.As(err, &opErr) || errors.As(err, &dnsErr) ||
		(errors.As(err, &timedOut) && timedOut.Timeout()) {
		return errViewerChatTransient
	}
	// Malformed frames, TLS trust errors and unknown errors fail closed.
	return errViewerChatProtocol
}

func (v publicViewerChat) get(ctx context.Context, addr string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return errViewerChatProtocol
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	res, err := v.http.Do(req)
	if err != nil {
		return viewerTransportError(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return viewerHTTPError(ctx, res.StatusCode)
	}
	const max = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return viewerTransportError(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(raw) > max || json.Unmarshal(raw, dst) != nil {
		return errViewerChatProtocol
	}
	return nil
}

type viewerLiveMetadata struct {
	Code    int
	Content struct {
		Status        string
		ChatChannelID string
		ChatActive    bool
		Adult         *bool
	}
}

const viewerRoomLookupTimeout = 1500 * time.Millisecond

// Resolve room and access together. Only a successful but incomplete polling
// response may fall through to live-detail; do not retry a denial or a 429.
func (v publicViewerChat) resolveRoom(parent context.Context, channel string) (string, error) {
	return v.resolveRoomWithTiming(parent, channel, nil)
}

func (v publicViewerChat) resolveRoomWithTiming(parent context.Context, channel string, timing *viewerChatTiming) (string, error) {
	ctx, cancel := context.WithTimeout(parent, viewerRoomLookupTimeout)
	defer cancel()
	urls := []string{v.statusBase + channel + "/live-status", v.liveBase + channel + "/live-detail"}
	for i, addr := range urls {
		stage := "metadata_status"
		if i == 1 {
			stage = "metadata_detail"
		}
		timing.begin(stage)
		var live viewerLiveMetadata
		var err error
		if v.roomLookup == nil {
			err = v.get(ctx, addr, &live)
		} else {
			var status int
			var raw []byte
			status, raw, err = v.roomLookup(ctx, channel, i == 1)
			if err != nil {
				err = viewerTransportError(ctx, err)
			} else if status != http.StatusOK {
				err = viewerHTTPError(ctx, status)
			} else if len(raw) > 1<<20 || json.Unmarshal(raw, &live) != nil {
				err = errViewerChatProtocol
			}
		}
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			if parent.Err() == nil && ctx.Err() == context.DeadlineExceeded {
				timing.end("timeout")
				return "", errViewerChatTransient
			}
			return "", err
		}
		if live.Code != http.StatusOK {
			return "", viewerHTTPError(ctx, live.Code)
		}
		c := live.Content
		if c.Adult != nil && *c.Adult {
			return "", errViewerChatUnavailable
		}
		if c.Status == "CLOSE" || c.Status == "CLOSED" {
			// Broadcast end does not close an active public chat. Use only the
			// room returned for this session; the guest READ grant is still required.
			if c.ChatActive && c.Adult != nil && viewerRoomID.MatchString(c.ChatChannelID) {
				timing.end("ok")
				return c.ChatChannelID, nil
			}
			return "", errViewerChatOffline
		}
		if c.Status != "" && c.Status != "OPEN" {
			return "", errViewerChatUnavailable
		}
		if c.Status == "OPEN" && c.Adult != nil && viewerRoomID.MatchString(c.ChatChannelID) {
			timing.end("ok")
			return c.ChatChannelID, nil
		}
		timing.end("incomplete")
	}
	return "", errViewerChatProtocol
}

// stream receives one channel in guest READ mode, without browser cookies.
// The caller owns the session lifetime; a rejected or ended stream stops.
func (v publicViewerChat) stream(ctx context.Context, channel string, emit func([]publicCollabRow)) error {
	return v.streamWithTiming(ctx, channel, emit, newViewerChatTiming())
}

func (v publicViewerChat) streamWithTiming(ctx context.Context, channel string, emit func([]publicCollabRow), timing *viewerChatTiming) error {
	var publish func(viewerStreamUpdate)
	if emit != nil {
		publish = func(update viewerStreamUpdate) {
			if !update.historyOnly {
				emit(update.rows)
			}
		}
	}
	return v.streamWithUpdates(ctx, channel, publish, timing)
}

func (v publicViewerChat) streamWithHistory(ctx context.Context, channel string, publish func(viewerStreamUpdate)) error {
	return v.streamWithUpdates(ctx, channel, publish, newViewerChatTiming())
}

func (v publicViewerChat) streamWithUpdates(ctx context.Context, channel string, publish func(viewerStreamUpdate), timing *viewerChatTiming) (streamErr error) {
	if timing != nil {
		defer func() { timing.finish(streamErr) }()
	}
	if !collabChannelID.MatchString(channel) || publish == nil {
		return errViewerChatProtocol
	}
	room, err := v.resolveRoomWithTiming(ctx, channel, timing)
	if err != nil {
		return err
	}
	q := url.Values{"channelId": {room}, "chatType": {"STREAMING"}}
	var token struct {
		Code    int
		Content struct{ AccessToken string }
	}
	timing.begin("token")
	if err := v.get(ctx, v.tokenURL+"?"+q.Encode(), &token); err != nil {
		return err
	}
	if token.Code != http.StatusOK {
		return viewerHTTPError(ctx, token.Code)
	}
	if token.Content.AccessToken == "" {
		return errViewerChatProtocol
	}
	timing.end("ok")
	timing.begin("ws_upgrade")
	conn, err := v.dial(ctx, room)
	if err != nil {
		return viewerTransportError(ctx, err)
	}
	timing.end("ok")
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	conn.SetReadLimit(1 << 20)
	send := func(cmd int, fields map[string]any) error {
		if fields == nil {
			fields = map[string]any{}
		}
		fields["ver"], fields["cmd"] = "2", cmd
		if err := conn.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
			return err
		}
		return conn.WriteJSON(fields)
	}
	timing.begin("session_send")
	if err := send(100, map[string]any{"svcid": "game", "cid": room, "tid": 1,
		"bdy": map[string]any{"uid": nil, "devType": 2001, "accTkn": token.Content.AccessToken, "auth": "READ"}}); err != nil {
		return viewerTransportError(ctx, err)
	}
	timing.end("ok")
	timing.begin("session_ack")
	limits := v.socketDeadlines
	if limits == (viewerSocketDeadlines{}) {
		limits = viewerSocketDeadlines{ack: 8 * time.Second, history: 8 * time.Second, idle: 75 * time.Second}
	}
	deadline := time.Now().Add(limits.ack)
	connected, historyPending := false, false
	var historyUntil time.Time
	var historyTimer *time.Timer
	var initialLive, initialHistory map[viewerReplayKey]int

	// Serialize the one status timer with socket publications. It never
	// reads, writes, or closes the websocket, and cannot publish once this
	// attempt is finished or its history reply was accepted.
	var eventMu sync.Mutex
	noticePending := false
	emit := func(update viewerStreamUpdate) {
		eventMu.Lock()
		defer eventMu.Unlock()
		if ctx.Err() != nil {
			return
		}
		switch update.history {
		case viewerHistoryPending:
			noticePending = true
		case viewerHistoryLate:
			if !noticePending {
				return
			}
			noticePending = false
		case viewerHistoryEmpty, viewerHistoryLoaded:
			noticePending = false
		}
		publish(update)
	}
	defer func() {
		if historyTimer != nil {
			historyTimer.Stop()
			eventMu.Lock()
			noticePending = false
			eventMu.Unlock()
		}
	}()
	for {
		if err := conn.SetReadDeadline(deadline); err != nil {
			return viewerTransportError(ctx, err)
		}
		var frame struct {
			Cmd     *int
			RetCode int
			CID     string
			Body    json.RawMessage `json:"bdy"`
		}
		err := conn.ReadJSON(&frame)
		now := time.Now()
		// Optional history can miss its target without poisoning the socket's
		// next read. Keep accepting the one pending reply and bounded overlap.
		if !historyUntil.IsZero() && !now.Before(historyUntil) {
			historyUntil = time.Time{}
			timing.end("late")
		}
		if err != nil {
			return viewerTransportError(ctx, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if frame.RetCode != 0 {
			return errViewerChatUnavailable
		}
		if frame.Cmd == nil || (frame.CID != "" && frame.CID != room) {
			return errViewerChatProtocol
		}
		switch *frame.Cmd {
		case 0:
			if err := send(10000, nil); err != nil {
				return viewerTransportError(ctx, err)
			}
			if connected {
				deadline = now.Add(limits.idle)
			}
		case 10100:
			var body struct{ SID string }
			if connected || json.Unmarshal(frame.Body, &body) != nil || body.SID == "" {
				return errViewerChatProtocol
			}
			connected = true
			timing.end("ok")
			timing.begin("history_send")
			if err := send(5101, map[string]any{"svcid": "game", "cid": room, "sid": body.SID, "tid": 2, "bdy": map[string]int{"recentMessageCount": viewerRecentCount}}); err != nil {
				return viewerTransportError(ctx, err)
			}
			timing.end("ok")
			timing.begin("history_wait")
			started := time.Now()
			deadline = started.Add(limits.idle)
			historyPending = true
			historyUntil = started.Add(limits.history)
			// Signal readiness without waiting for history or live rows.
			emit(viewerStreamUpdate{history: viewerHistoryPending})
			historyTimer = time.AfterFunc(time.Until(historyUntil), func() {
				emit(viewerStreamUpdate{history: viewerHistoryLate, historyOnly: true})
			})
		case 15101, 93101:
			if !connected {
				return errViewerChatProtocol
			}
			old := *frame.Cmd == 15101
			if old {
				if !historyPending {
					break // Duplicate history cannot extend liveness.
				}
				if historyUntil.IsZero() {
					timing.begin("history_decode_late")
				} else {
					timing.end("ok")
					timing.begin("history_decode")
				}
			}
			rows, err := decodePublicViewerRows(channel, room, frame.Body, old)
			if err != nil {
				return err
			}
			deadline = now.Add(limits.idle)
			var historyState viewerHistoryState
			if old {
				historyTimer.Stop()
				historyState = viewerHistoryLoaded
				if len(rows) == 0 {
					historyState = viewerHistoryEmpty
				}
				rows = dedupeViewerReplay(rows, initialLive, &initialHistory)
				initialLive = nil
				historyPending = false
				historyUntil = time.Time{}
			}
			if !old {
				if historyPending {
					if initialLive == nil {
						initialLive = make(map[viewerReplayKey]int)
					}
					for _, row := range rows {
						if len(initialLive) >= 300 {
							break
						}
						if row.viewerAuthor != "" && row.SentAt > 0 {
							initialLive[viewerKey(row)]++
						}
					}
				} else if len(initialHistory) > 0 {
					rows = dedupeViewerReplay(rows, initialHistory, nil)
				}
			}
			if old && timing != nil {
				result := "ok"
				if len(rows) == 0 {
					result = "empty"
				}
				timing.end(result)
			}
			if len(rows) > 0 {
				timing.noteRows(old)
			}
			if old || len(rows) > 0 {
				emit(viewerStreamUpdate{rows: rows, history: historyState})
			}
		case 94005, 94006, 94008, 94015:
			// End on permission or moderation changes until parity is verified.
			return errViewerChatUnavailable
		}
		if connected && historyUntil.IsZero() && timing != nil && timing.firstRows {
			timing.finish(nil)
		}
	}
}

type viewerReplayKey struct {
	author, text string
	time         int64
}

func viewerKey(row publicCollabRow) viewerReplayKey {
	return viewerReplayKey{row.viewerAuthor, row.Text, row.SentAt}
}

// Consume only cross-source duplicates (snapshot versus live), never repeated
// live messages. The snapshot and pre-snapshot state are bounded per room.
func dedupeViewerReplay(rows []publicCollabRow, other map[viewerReplayKey]int, remember *map[viewerReplayKey]int) []publicCollabRow {
	out := rows[:0]
	for _, row := range rows {
		key := viewerKey(row)
		if key.author != "" && key.time > 0 {
			if n := other[key]; n > 0 {
				if n == 1 {
					delete(other, key)
				} else {
					other[key] = n - 1
				}
				continue
			}
			if remember != nil {
				if *remember == nil {
					*remember = make(map[viewerReplayKey]int)
				}
				(*remember)[key]++
			}
		}
		out = append(out, row)
	}
	return out
}

// Key only on fields observed on actual viewer frames, never on a display
// name. The unexported row field never enters a UI JSON or persisted record.
func readViewerAuthor(uid, profileHash json.RawMessage, sentAt int64) string {
	if sentAt <= 0 {
		return ""
	}
	read := func(raw json.RawMessage) string {
		var value string
		if json.Unmarshal(raw, &value) != nil || !viewerAuthorID.MatchString(value) {
			return ""
		}
		return strings.ToLower(value)
	}
	a, b := read(uid), read(profileHash)
	if a != "" && b != "" && a != b {
		return ""
	}
	if a != "" {
		return a
	}
	return b
}

// The public chat shows role, donation ranking, subscription, then selected
// activities (channel before global, in the viewer's selected order).
type collabProfileBadge struct {
	URL   string `json:"url"`
	Label string `json:"label,omitempty"`
}
type viewerBadgeImage struct {
	ImageURL, Title, Scope string
	Activated              bool
}
type viewerDisplayProfile struct {
	Nickname          string
	UserIDHash        json.RawMessage
	UserRoleCode      string
	Title             struct{ Name, Color string }
	Badge             *viewerBadgeImage
	StreamingProperty struct {
		NicknameColor           struct{ ColorCode string }
		RealTimeDonationRanking struct{ Badge *viewerBadgeImage }
		Subscription            struct {
			Badge    *viewerBadgeImage
			TierName string
		}
	}
	ViewerBadges []struct {
		Badge       viewerBadgeImage
		ActivatedV2 *bool
		Order       int
	}
	ActivityBadges []viewerBadgeImage
}

const maxCollabBadges = 7

func appendCollabBadge(out []collabProfileBadge, addr, label string) []collabProfileBadge {
	if len(out) >= maxCollabBadges {
		return out
	}
	addr = safeCollabEmojiURL(addr)
	if addr == "" {
		return out
	}
	if len(label) > 240 {
		label = ""
	}
	return append(out, collabProfileBadge{URL: addr, Label: label})
}

func cleanCollabBadges(input []collabProfileBadge) []collabProfileBadge {
	var out []collabProfileBadge
	for _, b := range input {
		out = appendCollabBadge(out, b.URL, b.Label)
		if len(out) == maxCollabBadges {
			break
		}
	}
	return out
}

func (p *viewerDisplayProfile) displayBadges() []collabProfileBadge {
	var out []collabProfileBadge
	add := func(b *viewerBadgeImage, fallback string) {
		if b == nil {
			return
		}
		label := b.Title
		if label == "" {
			label = fallback
		}
		out = appendCollabBadge(out, b.ImageURL, label)
	}
	add(p.Badge, p.Title.Name)
	add(p.StreamingProperty.RealTimeDonationRanking.Badge, "후원 순위")
	add(p.StreamingProperty.Subscription.Badge, p.StreamingProperty.Subscription.TierName)
	if entries := p.ViewerBadges; entries != nil {
		filter := len(entries) > 0 && entries[0].ActivatedV2 != nil
		sort.SliceStable(entries, func(i, j int) bool {
			a, b := entries[i], entries[j]
			if (a.Badge.Scope == "CHANNEL") != (b.Badge.Scope == "CHANNEL") {
				return a.Badge.Scope == "CHANNEL"
			}
			return a.Order < b.Order
		})
		for _, e := range entries {
			if !filter || (e.ActivatedV2 != nil && *e.ActivatedV2) {
				add(&e.Badge, "활동 배지")
			}
		}
	} else {
		for _, b := range p.ActivityBadges {
			if b.Activated {
				add(&b, "활동 배지")
			}
		}
	}
	return out
}

func (p *viewerDisplayProfile) nicknamePaint(room string) (string, string, string) {
	code := p.StreamingProperty.NicknameColor.ColorCode
	spec := collabViewerColors[code]
	// The native site ignores base CD picks for staff roles in its cached
	// chat color; effect/premium picks still have their own presentation.
	if strings.HasPrefix(code, "CD") {
		switch strings.ToUpper(p.UserRoleCode) {
		case "STREAMER", "MANAGER", "STREAMING_CHANNEL_MANAGER", "STREAMING_CHAT_MANAGER":
			spec = collabViewerPaint{}
		}
	}
	if collabChatColor.MatchString(p.Title.Color) {
		spec = collabViewerPaint{start: p.Title.Color}
	}
	if spec.start == "" {
		spec.start = code
	} // Older/direct 6-digit RGB profiles.
	hex := strings.TrimPrefix(spec.start, "#")
	c, err := strconv.ParseUint(hex, 16, 24)
	if len(hex) != 6 || err != nil {
		// CC000, an unset color and an unrecognized code all use the
		// public chat's 40-color palette, keyed by profile and CHAT room ID.
		var author string
		_ = json.Unmarshal(p.UserIDHash, &author)
		sum := 0
		for _, unit := range utf16.Encode([]rune(author + room)) {
			sum += int(unit)
		}
		spec = collabViewerColors[fmt.Sprintf("CD%03d", sum%40+1)]
		c, _ = strconv.ParseUint(spec.start[1:], 16, 24)
	}
	return fmt.Sprintf("rgb(%d,%d,%d)", c>>16, (c>>8)&255, c&255), spec.end, spec.highlight
}

func decodePublicViewerRows(channel, room string, raw json.RawMessage, history bool) ([]publicCollabRow, error) {
	var messages []struct {
		Msg               string
		Content           string
		MsgTime           int64
		MessageTime       int64
		CreateTime        int64
		MsgTypeCode       int
		MessageTypeCode   int
		MsgStatusType     string
		MessageStatusType string
		UID               json.RawMessage
		UserID            json.RawMessage
		Profile           json.RawMessage
		Extras            json.RawMessage
	}
	if history {
		var body struct{ MessageList json.RawMessage }
		if json.Unmarshal(raw, &body) != nil || len(body.MessageList) == 0 {
			return nil, errViewerChatProtocol
		}
		raw = body.MessageList
	}
	if json.Unmarshal(raw, &messages) != nil || messages == nil || len(messages) > 300 {
		return nil, errViewerChatProtocol
	}
	out := make([]publicCollabRow, 0, len(messages))
	for _, m := range messages {
		msg := m.Msg
		msgTime := m.MsgTime
		msgTypeCode := m.MsgTypeCode
		msgStatusType := m.MsgStatusType
		uid := m.UID
		if history {
			if m.Content != "" {
				msg = m.Content
			}
			if m.MessageTime != 0 {
				msgTime = m.MessageTime
			} else if m.CreateTime != 0 {
				msgTime = m.CreateTime
			}
			if m.MessageTypeCode != 0 {
				msgTypeCode = m.MessageTypeCode
			}
			if m.MessageStatusType != "" {
				msgStatusType = m.MessageStatusType
			}
			if len(m.UserID) > 0 {
				uid = m.UserID
			}
		}
		if msgTypeCode != 1 || msgStatusType != "NORMAL" || strings.TrimSpace(msg) == "" {
			continue
		}
		var profile viewerDisplayProfile
		p := bytes.TrimSpace(m.Profile)
		if len(p) > 0 && p[0] == '"' {
			var embedded string
			if json.Unmarshal(p, &embedded) != nil {
				continue
			}
			p = []byte(embedded)
		}
		if json.Unmarshal(p, &profile) != nil || strings.TrimSpace(profile.Nickname) == "" {
			continue
		}
		var rawEmojis map[string]string
		if ex := bytes.TrimSpace(m.Extras); len(ex) > 0 {
			if ex[0] == '"' {
				var embedded string
				if json.Unmarshal(ex, &embedded) == nil {
					ex = bytes.TrimSpace([]byte(embedded))
				} else {
					ex = nil
				}
			}
			if len(ex) > 0 {
				var extras struct{ Emojis json.RawMessage }
				if json.Unmarshal(ex, &extras) == nil {
					if em := bytes.TrimSpace(extras.Emojis); len(em) > 0 && em[0] == '{' {
						_ = json.Unmarshal(em, &rawEmojis)
					}
				}
			}
		}
		row := publicCollabRow{Channel: channel, Nick: profile.Nickname, Text: msg, SentAt: msgTime, History: history,
			Emojis:       sanitizeCollabEmojis(msg, rawEmojis),
			viewerAuthor: readViewerAuthor(uid, profile.UserIDHash, msgTime)}
		row.Badges = profile.displayBadges()
		row.Color, row.GradientEnd, row.Highlight = profile.nicknamePaint(room)
		out = append(out, row)
	}
	return out, nil
}
