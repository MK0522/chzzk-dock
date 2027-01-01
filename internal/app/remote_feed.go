package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"chzzk-dock/internal/core"
)

func remoteFeedEnabled(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return r.URL.Query().Get("remote") == "1" && r.Header.Get("Sec-Fetch-Site") == "same-origin" &&
		(origin == "" || origin == "http://"+r.Host)
}

func (s *Server) subscribeRemoteFeed() func() {
	h := &s.remoteFeedHub
	h.Lock()
	if h.clients == 0 {
		ctx, cancel := context.WithCancel(context.Background())
		h.stop = cancel
		go s.watchRemoteChannel(ctx)
	}
	h.clients++
	h.Unlock()
	return func() {
		h.Lock()
		defer h.Unlock()
		h.clients--
		if h.clients == 0 && h.stop != nil {
			h.stop()
			h.stop = nil
		}
	}
}

func (s *Server) watchRemoteChannel(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		cid := s.GetCachedActiveChannelId()
		if channelIdRegex.MatchString(cid) {
			s.watchRemoteAccount(ctx, cid)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) watchRemoteAccount(ctx context.Context, cid string) {
	active, generation := s.dockAccountSnapshot()
	if active != cid {
		return
	}
	account := remoteHistoryAccount{cid, generation}
	request, sessionCurrent := s.partySession(cid)
	current := func() bool {
		channel, revision := s.dockAccountSnapshot()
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
				if kind == "fever-state" || kind == "fevertimeNewsFeed" {
					s.invalidateFeverSection(account)
				}
				sequence++
				emitRemoteFeed(s.sendDockEvent, remoteFeedWire{Channel: cid, Kind: kind, Generation: generation, Sequence: sequence, Item: data}, current)
				if kind != "disconnected" && kind != "fever-state" && kind != "fever-alert" {
					s.remoteHistory.schedule(account)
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
