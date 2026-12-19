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
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// Viewer protocol, not the developer API. Keep this transport separate from
// the renderer; unsupported viewer sessions fall back to the original chat page.
type publicViewerChat struct {
	http               *http.Client
	liveBase, tokenURL string
	dial               func(context.Context, string) (*websocket.Conn, error)
}

var (
	// Unavailable is definitive for this guest session: no network retry.
	errViewerChatUnavailable = errors.New("public viewer chat unavailable")
	errViewerChatTransient   = errors.New("public viewer chat temporarily unavailable")
)
var (
	viewerRoomID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	viewerAuthorID = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

func newPublicViewerChat() publicViewerChat {
	return publicViewerChat{
		http:     &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		liveBase: "https://api.chzzk.naver.com/service/v3/channels/",
		tokenURL: "https://comm-api.game.naver.com/nng_main/v1/chats/access-token",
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
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return errViewerChatTransient
	default:
		// Explicit rejection, authentication/age/access gates, unsupported
		// endpoints and unexpected redirects never trigger a guest retry.
		return errViewerChatUnavailable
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
		return errViewerChatTransient
	}
	if errors.Is(err, errViewerChatUnavailable) {
		return errViewerChatUnavailable
	}
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		switch closeErr.Code {
		case websocket.CloseGoingAway, websocket.CloseAbnormalClosure, websocket.CloseInternalServerErr,
			websocket.CloseServiceRestart, websocket.CloseTryAgainLater:
			return errViewerChatTransient
		default:
			// Normal end, policy violation, and protocol rejection are final.
			return errViewerChatUnavailable
		}
	}
	var verification *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var certificate x509.CertificateInvalidError
	var record tls.RecordHeaderError
	if errors.As(err, &verification) || errors.As(err, &authority) || errors.As(err, &hostname) ||
		errors.As(err, &certificate) || errors.As(err, &record) {
		return errViewerChatUnavailable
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
	return errViewerChatUnavailable
}

func (v publicViewerChat) get(ctx context.Context, addr string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return errViewerChatUnavailable
	}
	req.Header.Set("Accept", "application/json")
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
		return errViewerChatUnavailable
	}
	return nil
}

// stream receives one channel in guest READ mode, without browser cookies.
// The caller owns the session lifetime; a rejected or ended stream stops.
func (v publicViewerChat) stream(ctx context.Context, channel string, emit func([]publicCollabRow)) error {
	if !collabChannelID.MatchString(channel) || emit == nil {
		return errViewerChatUnavailable
	}
	var live struct {
		Code    int
		Content struct {
			Status        string
			ChatChannelID string
			Adult         *bool
		}
	}
	if err := v.get(ctx, v.liveBase+channel+"/live-detail", &live); err != nil {
		return err
	}
	if live.Code != http.StatusOK {
		return viewerHTTPError(ctx, live.Code)
	}
	if live.Content.Status != "OPEN" || live.Content.Adult == nil || *live.Content.Adult ||
		!viewerRoomID.MatchString(live.Content.ChatChannelID) {
		return errViewerChatUnavailable
	}
	room := live.Content.ChatChannelID
	q := url.Values{"channelId": {room}, "chatType": {"STREAMING"}}
	var token struct {
		Code    int
		Content struct{ AccessToken string }
	}
	if err := v.get(ctx, v.tokenURL+"?"+q.Encode(), &token); err != nil {
		return err
	}
	if token.Code != http.StatusOK {
		return viewerHTTPError(ctx, token.Code)
	}
	if token.Content.AccessToken == "" {
		return errViewerChatUnavailable
	}
	conn, err := v.dial(ctx, room)
	if err != nil {
		return viewerTransportError(ctx, err)
	}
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
	if err := send(100, map[string]any{"svcid": "game", "cid": room, "tid": 1,
		"bdy": map[string]any{"uid": nil, "devType": 2001, "accTkn": token.Content.AccessToken, "auth": "READ"}}); err != nil {
		return viewerTransportError(ctx, err)
	}
	deadline := time.Now().Add(8 * time.Second)
	connected, recent := false, false
	var initialLive, initialHistory map[viewerReplayKey]int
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
		if err := conn.ReadJSON(&frame); err != nil {
			return viewerTransportError(ctx, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if frame.Cmd == nil || frame.RetCode != 0 || (frame.CID != "" && frame.CID != room) {
			return errViewerChatUnavailable
		}
		if recent {
			deadline = time.Now().Add(75 * time.Second)
		}
		switch *frame.Cmd {
		case 0:
			if err := send(10000, nil); err != nil {
				return viewerTransportError(ctx, err)
			}
		case 10100:
			var body struct{ SID string }
			if connected || json.Unmarshal(frame.Body, &body) != nil || body.SID == "" {
				return errViewerChatUnavailable
			}
			connected = true
			if err := send(5101, map[string]any{"svcid": "game", "cid": room, "sid": body.SID, "tid": 2, "bdy": map[string]int{"recentMessageCount": viewerRecentCount}}); err != nil {
				return viewerTransportError(ctx, err)
			}
		case 15101, 93101:
			if !connected {
				return errViewerChatUnavailable
			}
			old := *frame.Cmd == 15101
			if old && recent {
				continue
			}
			rows, err := decodePublicViewerRows(channel, frame.Body, old)
			if err != nil {
				return errViewerChatUnavailable
			}
			if old {
				rows = dedupeViewerReplay(rows, initialLive, &initialHistory)
				initialLive = nil
				recent = true
				deadline = time.Now().Add(75 * time.Second)
			}
			if !old {
				if !recent {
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
			if old || len(rows) > 0 {
				emit(rows)
			}
		case 94005, 94006, 94008, 94015:
			// End on permission or moderation changes until parity is verified.
			return errViewerChatUnavailable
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

func decodePublicViewerRows(channel string, raw json.RawMessage, history bool) ([]publicCollabRow, error) {
	var messages []struct {
		Msg           string
		MsgTime       int64
		MsgTypeCode   int
		MsgStatusType string
		UID           json.RawMessage
		Profile       json.RawMessage
	}
	if history {
		var body struct{ MessageList json.RawMessage }
		if json.Unmarshal(raw, &body) != nil || len(body.MessageList) == 0 {
			return nil, errViewerChatUnavailable
		}
		raw = body.MessageList
	}
	if json.Unmarshal(raw, &messages) != nil || messages == nil || len(messages) > 300 {
		return nil, errViewerChatUnavailable
	}
	out := make([]publicCollabRow, 0, len(messages))
	for _, m := range messages {
		if m.MsgTypeCode != 1 || m.MsgStatusType != "NORMAL" || strings.TrimSpace(m.Msg) == "" {
			continue
		}
		var profile struct {
			Nickname          string
			UserIDHash        json.RawMessage
			StreamingProperty struct{ NicknameColor struct{ ColorCode string } }
		}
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
		row := publicCollabRow{Channel: channel, Nick: profile.Nickname, Text: m.Msg, SentAt: m.MsgTime, History: history,
			viewerAuthor: readViewerAuthor(m.UID, profile.UserIDHash, m.MsgTime)}
		hex := strings.TrimPrefix(profile.StreamingProperty.NicknameColor.ColorCode, "#")
		if len(hex) == 6 {
			if c, err := strconv.ParseUint(hex, 16, 24); err == nil {
				row.Color = fmt.Sprintf("rgb(%d,%d,%d)", c>>16, (c>>8)&255, c&255)
			}
		}
		out = append(out, row)
	}
	return out, nil
}
