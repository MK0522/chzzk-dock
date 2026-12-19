package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"chzzk-dock/core"
	"github.com/gorilla/websocket"
)

// One upstream connection for all main docks, including the standalone remote.
var remoteFeedHub struct {
	sync.Mutex
	clients int
	stop    context.CancelFunc
}

func remoteFeedEnabled(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return r.URL.Query().Get("remote") == "1" && r.Header.Get("Sec-Fetch-Site") == "same-origin" &&
		(origin == "" || origin == "http://"+r.Host)
}

func subscribeRemoteFeed() func() {
	h := &remoteFeedHub
	h.Lock()
	if h.clients == 0 {
		ctx, cancel := context.WithCancel(context.Background())
		h.stop = cancel
		go watchRemoteChannel(ctx)
	}
	h.clients++
	h.Unlock()
	return func() {
		h.Lock()
		defer h.Unlock()
		h.clients--
		if h.clients == 0 {
			h.stop()
		}
	}
}

func watchRemoteChannel(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		cid := GetCachedActiveChannelId()
		if channelIdRegex.MatchString(cid) {
			watchRemoteAccount(ctx, cid)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func watchRemoteAccount(ctx context.Context, cid string) {
	active, generation := dockAccountSnapshot()
	if active != cid {
		return
	}
	account := remoteHistoryAccount{cid, generation}
	request, sessionCurrent := partySession(cid)
	current := func() bool {
		channel, revision := dockAccountSnapshot()
		return channel == cid && revision == generation && sessionCurrent()
	}
	if !current() {
		return
	}
	session, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-session.Done():
				return
			case <-ticker.C:
				if !current() {
					cancel()
					return
				}
			}
		}
	}()
	var stage string
	var httpCode int
	get := func(failure, path string, dest any) bool {
		reqCtx, stop := context.WithTimeout(session, 10*time.Second)
		defer stop()
		status, data, err := request(reqCtx, http.MethodGet, "/manage/v1"+path, nil, "")
		stage, httpCode = failure, status
		return err == nil && status == 200 && current() && json.Unmarshal(data, dest) == nil
	}

	delay := 3 * time.Second
	var sequence uint64
	for session.Err() == nil && current() {
		started := time.Now()
		var info struct {
			Content struct {
				ID string `json:"newsFeedSessionIOChannelId"`
			}
		}
		var target struct {
			Content struct {
				SessionURL string `json:"sessionUrl"`
			}
		}
		if get("INFO_FAILED", "/channels/"+cid+"/streaming-info", &info) && info.Content.ID != "" &&
			get("SESSION_FAILED", "/alerts/"+url.PathEscape(info.Content.ID)+"/session-url", &target) {
			stage, httpCode = "CONNECT_FAILED", 0
			readRemoteSocket(session, target.Content.SessionURL, func(kind string, data json.RawMessage) {
				if !current() || session.Err() != nil {
					return
				}
				if kind == "connected" {
					stage = "DISCONNECTED"
					core.RemoteFeedEvent("CONNECTED", 0, 0)
				}
				sequence++
				emitRemoteFeed(sendDockEvent, remoteFeedWire{Channel: cid, Kind: kind, Generation: generation, Sequence: sequence, Item: data}, current)
				if kind != "disconnected" {
					remoteHistory.schedule(account)
				}
			})
		}

		if session.Err() != nil || !current() {
			return
		}
		if time.Since(started) > time.Minute {
			delay = 3 * time.Second
		}
		core.RemoteFeedEvent(stage, httpCode, delay)
		select {
		case <-session.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, time.Minute)
	}
}

// Session URLs are temporary credentials. Never log or forward them to a dock.
func remoteSocketURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "wss") || (u.Port() != "" && u.Port() != "443") {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if host != "chzzk.naver.com" && !strings.HasSuffix(host, ".chzzk.naver.com") && !strings.HasSuffix(host, ".nchat.naver.com") {
		return nil
	}
	return u
}

// Studio uses Socket.IO protocol 4 over Engine.IO 3 (client-initiated heartbeat).
func readRemoteSocket(ctx context.Context, raw string, emit func(string, json.RawMessage)) {
	u := remoteSocketURL(raw)
	if u == nil {
		return
	}
	namespace := strings.TrimSuffix(u.EscapedPath(), "/")
	q := u.Query()
	q.Set("EIO", "3")
	q.Set("transport", "websocket")
	u.Scheme = "wss"
	u.Path = "/socket.io/"
	u.RawPath = ""
	u.RawQuery = q.Encode()
	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second}
	conn, _, err := dialer.DialContext(ctx, u.String(), http.Header{"Origin": {"https://studio.chzzk.naver.com"}})
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetReadLimit(512 << 10)
	send := func(packet string) bool {
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return conn.WriteMessage(websocket.TextMessage, []byte(packet)) == nil
	}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, hello, err := conn.ReadMessage()
	var config struct{ PingInterval, PingTimeout int }
	if err != nil || len(hello) < 2 || hello[0] != '0' || json.Unmarshal(hello[1:], &config) != nil || config.PingInterval < 1000 || config.PingInterval > 120000 || config.PingTimeout < 1 || config.PingTimeout > 120000 {
		return
	}
	interval := time.Duration(config.PingInterval) * time.Millisecond
	timeout := interval + time.Duration(config.PingTimeout)*time.Millisecond
	if namespace != "" && !send("40"+namespace+",") {
		return
	}
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-finished:
				return
			case <-ticker.C:
				if !send("2") {
					conn.Close()
					return
				}
			}
		}
	}()
	connected := false
	for {
		conn.SetReadDeadline(time.Now().Add(timeout))
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		packet := string(data)
		switch {
		case packet == "1" || strings.HasPrefix(packet, "41") || strings.HasPrefix(packet, "44"):
			return
		case strings.HasPrefix(packet, "40") && !connected && (namespace == "" || strings.HasPrefix(packet, "40"+namespace+",")):
			connected = true
			emit("connected", nil)
			defer emit("disconnected", nil)
		case connected && strings.HasPrefix(packet, "42"):
			if (namespace == "" && strings.HasPrefix(packet, "42/")) || (namespace != "" && !strings.HasPrefix(packet, "42"+namespace+",")) {
				continue
			}
			kind, item := remoteFeedPacket(packet)
			if kind != "" {
				emit(kind, item)
			}
		}
	}
}

// Only send display fields to the UI. Full actions and mission data come from HTTP.
func remoteFeedPacket(packet string) (string, json.RawMessage) {
	i := strings.IndexByte(packet, '[')
	var args []json.RawMessage
	if i < 2 || json.Unmarshal([]byte(packet[i:]), &args) != nil || len(args) < 1 {
		return "", nil
	}
	var kind string
	if json.Unmarshal(args[0], &kind) != nil {
		return "", nil
	}
	switch kind {
	case "donationControl", "donationSetting":
		return "state", nil
	case "liveAdSync":
		return "ad-state", nil
	case "donation", "partyDonationStart", "partyDonationFinish", "partyFinish", "partyMember", "follow", "subscription", "subscriptionGift", "liveAd", "productPurchase":
	default:
		return "", nil
	}
	if len(args) < 2 {
		return "refresh", nil
	}
	raw := args[1]
	var str string
	if json.Unmarshal(raw, &str) == nil {
		raw = []byte(str)
	}
	var item map[string]json.RawMessage
	var feedType string
	if json.Unmarshal(raw, &item) != nil || json.Unmarshal(item["newsFeedType"], &feedType) != nil || feedType == "" {
		return "refresh", nil
	}
	out := map[string]any{}
	for _, key := range []string{"newsFeedNo", "newsFeedType", "donationId", "createdDate", "anonymous", "payAmount", "donationAmount", "donationText", "donationVideoDescription", "message", "title", "isPlaying", "isPlayed"} {
		if value, ok := item[key]; ok {
			out[key] = value
		}
	}
	var user struct {
		Nickname string `json:"nickname"`
	}
	if (item["anonymous"] == nil || string(item["anonymous"]) == "false") && json.Unmarshal(item["user"], &user) == nil {
		out["user"] = user
	}
	var extra string
	var fields map[string]json.RawMessage
	if json.Unmarshal(item["extraJson"], &extra) == nil && json.Unmarshal([]byte(extra), &fields) == nil {
		for _, key := range []string{"payAmount", "donationAmount", "donationText", "message"} {
			if out[key] == nil && fields[key] != nil {
				out[key] = fields[key]
			}
		}
	}
	for key, data := range out {
		if v, ok := data.(json.RawMessage); ok && len(v) > 0 && (v[0] == '{' || v[0] == '[') {
			delete(out, key)
		}
	}
	encoded, _ := json.Marshal(out)
	return kind, encoded
}
