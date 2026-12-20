package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
	"time"

	"chzzk-dock/core"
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
			core.ReadRemoteSocket(session, target.Content.SessionURL, func(kind string, data json.RawMessage) {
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
