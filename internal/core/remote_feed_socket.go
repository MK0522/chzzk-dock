package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// RemoteSocketURL validates temporary Studio Socket.IO session URLs.
// Never log or forward them to a dock.
func RemoteSocketURL(raw string) *url.URL {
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

// ReadRemoteSocket connects to Studio's Socket.IO protocol 4 over Engine.IO 3
// (client-initiated heartbeat) and emits filtered display events.
func ReadRemoteSocket(ctx context.Context, raw string, emit func(string, json.RawMessage)) {
	u := RemoteSocketURL(raw)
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
			kind, item := RemoteFeedPacket(packet)
			if kind != "" {
				emit(kind, item)
			}
		}
	}
}

// RemoteFeedPacket extracts only display fields for the UI. Full actions and
// mission data come from HTTP.
func RemoteFeedPacket(packet string) (string, json.RawMessage) {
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
	case "donationSetting":
		if len(args) >= 2 {
			raw := args[1]
			var str string
			if json.Unmarshal(raw, &str) == nil {
				raw = []byte(str)
			}
			var update struct {
				DonationType string `json:"donationType"`
				Activation   *bool  `json:"activationAlertActive,omitempty"`
				Level        *bool  `json:"levelAchievedAlertActive,omitempty"`
				Best         *bool  `json:"bestLevelAlertActive,omitempty"`
				Volume       *int   `json:"alertVolume,omitempty"`
			}
			if json.Unmarshal(raw, &update) == nil && update.DonationType == "FEVERTIME" {
				if update.Volume != nil && (*update.Volume < 0 || *update.Volume > 100) {
					update.Volume = nil
				}
				if update.Activation == nil && update.Level == nil && update.Best == nil && update.Volume == nil {
					return "", nil
				}
				data, _ := json.Marshal(update)
				return "fever-alert", data
			}
		}
		return "state", nil
	case "donationControl":
		return "state", nil
	case "studioMessage":
		if len(args) < 2 {
			return "", nil
		}
		raw := args[1]
		var str string
		if json.Unmarshal(raw, &str) == nil {
			raw = []byte(str)
		}
		var msg struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &msg) == nil && msg.Type == "FEVERTIME" {
			return "fever-state", nil
		}
		return "", nil
	case "liveAdSync":
		return "ad-state", nil
	case "donation", "partyDonationStart", "partyDonationFinish", "partyFinish", "partyMember", "follow", "subscription", "subscriptionGift", "liveAd", "productPurchase", "fevertimeNewsFeed":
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
		if kind == "fevertimeNewsFeed" && (feedType == "FEVERTIME_ACTIVATED" || feedType == "FEVERTIME_NEW_RECORD" || feedType == "FEVERTIME_ENDED") {
			for _, key := range []string{"currentLevel", "nextLevelFilledPoints", "nextLevelTargetPoints", "participantCount", "donationCheeseAmount", "newSubscriptionCount"} {
				var n *int64
				if json.Unmarshal(fields[key], &n) == nil && n != nil && *n >= 0 {
					out[key] = *n
				}
			}
			// Leader identity, if present, is restricted to display nickname.
			var leader struct {
				Nickname string `json:"nickname"`
			}
			if json.Unmarshal(fields["leader"], &leader) == nil && leader.Nickname != "" {
				out["leader"] = leader
			}
		}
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

// FilterFeverHistory keeps only the same display fields allowed in the live feed.
func FilterFeverHistory(feeds []json.RawMessage) {
	for i, raw := range feeds {
		var kind struct {
			Type string `json:"newsFeedType"`
		}
		if json.Unmarshal(raw, &kind) != nil {
			continue
		}
		switch kind.Type {
		case "FEVERTIME_ACTIVATED", "FEVERTIME_NEW_RECORD", "FEVERTIME_ENDED":
			_, clean := RemoteFeedPacket("42[\"fevertimeNewsFeed\"," + string(raw) + "]")
			if clean != nil {
				feeds[i] = clean
			}
		}
	}
}
