package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"image/jpeg"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

const (
	obsThumbnailLimit = 5 * 1024 * 1024
	obsThumbnailSlots = 4
	obsThumbnailTTL   = 15 * time.Second
	obsThumbnailJob   = "X-ChzzkDock-Thumbnail-Job"
	obsThumbnailKey   = "X-ChzzkDock-Thumbnail-Key"
	obsThumbnailUser  = "X-ChzzkDock-Channel"
)

type obsThumbnailTicket struct {
	Writer string `json:"writer"`
	Reader string `json:"reader"`
}

type obsThumbnailSlot struct {
	obsThumbnailTicket
	channel string
	current func() bool
	timer   *time.Timer
	busy    bool
	jpeg    []byte
}

type obsThumbnailInbox struct {
	mu   sync.Mutex
	jobs map[string]*obsThumbnailSlot
}

var obsThumbnailCaptures obsThumbnailInbox

func obsThumbnailHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func obsThumbnailNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (in *obsThumbnailInbox) reserve(id, channel string, current func() bool) (obsThumbnailTicket, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if len(in.jobs) >= obsThumbnailSlots || in.jobs[id] != nil {
		return obsThumbnailTicket{}, false
	}
	writer, err := obsThumbnailNonce()
	if err != nil {
		return obsThumbnailTicket{}, false
	}
	reader, err := obsThumbnailNonce()
	if err != nil {
		return obsThumbnailTicket{}, false
	}
	if in.jobs == nil {
		in.jobs = make(map[string]*obsThumbnailSlot)
	}
	slot := &obsThumbnailSlot{obsThumbnailTicket: obsThumbnailTicket{writer, reader}, channel: channel, current: current}
	in.jobs[id] = slot
	slot.timer = time.AfterFunc(obsThumbnailTTL, func() {
		in.mu.Lock()
		defer in.mu.Unlock()
		if in.jobs[id] == slot {
			delete(in.jobs, id)
		}
	})
	return slot.obsThumbnailTicket, true
}

func (in *obsThumbnailInbox) beginWrite(id, key string) *obsThumbnailSlot {
	in.mu.Lock()
	defer in.mu.Unlock()
	slot := in.jobs[id]
	if slot == nil || slot.Writer != key || slot.busy {
		return nil
	}
	slot.busy = true
	return slot
}

func (in *obsThumbnailInbox) finishWrite(id string, slot *obsThumbnailSlot, jpeg []byte) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.jobs[id] != slot {
		return false
	}
	if len(jpeg) == 0 {
		slot.timer.Stop()
		delete(in.jobs, id)
		return false
	}
	slot.jpeg = jpeg
	return true
}

func (in *obsThumbnailInbox) take(id, key, channel string) *obsThumbnailSlot {
	in.mu.Lock()
	defer in.mu.Unlock()
	slot := in.jobs[id]
	if slot == nil || slot.Reader != key || slot.channel != channel || len(slot.jpeg) == 0 {
		return nil
	}
	slot.timer.Stop()
	delete(in.jobs, id)
	return slot
}

func obsThumbnailLocalRequest(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	return err == nil && peer.Addr().Unmap().IsLoopback() &&
		r.Host == "127.0.0.1:"+strconv.Itoa(activeHttpPort) && r.URL.RawQuery == ""
}

func handleOBSPluginThumbnail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	key, id := r.Header.Get(obsThumbnailKey), r.Header.Get(obsThumbnailJob)
	if !obsThumbnailLocalRequest(r) || !obsThumbnailHex(id, 32) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	step := r.PathValue("step")
	if step != "write" {
		fetchSite := r.Header.Get("Sec-Fetch-Site")
		if r.Header.Get("Origin") != "http://"+r.Host || (fetchSite != "" && fetchSite != "same-origin") ||
			r.ContentLength != 0 || r.Header.Get(obsThumbnailUser) == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
	}

	switch step {
	case "reserve":
		session, ok := captureBroadcastChannelSession(w, r)
		if !ok {
			return
		}
		ticket, ok := obsThumbnailCaptures.reserve(id, session.channel, session.current)
		if !ok {
			w.WriteHeader(http.StatusConflict)
			return
		}
		respondOK(w, ticket)
	case "write":
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" ||
			r.Header.Get("Content-Type") != "image/jpeg" || !obsThumbnailHex(key, 32) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.ContentLength <= 0 || r.ContentLength > obsThumbnailLimit {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		slot := obsThumbnailCaptures.beginWrite(id, key)
		if slot == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !slot.current() {
			obsThumbnailCaptures.finishWrite(id, slot, nil)
			w.WriteHeader(http.StatusConflict)
			return
		}
		pixels := make([]byte, int(r.ContentLength))
		_, err := io.ReadFull(r.Body, pixels)
		if err != nil || !obsThumbnailValidJPEG(pixels) {
			obsThumbnailCaptures.finishWrite(id, slot, nil)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !slot.current() || !obsThumbnailCaptures.finishWrite(id, slot, pixels) {
			obsThumbnailCaptures.finishWrite(id, slot, nil)
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "read":
		if !obsThumbnailHex(key, 32) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		slot := obsThumbnailCaptures.take(id, key, r.Header.Get(obsThumbnailUser))
		if slot == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !slot.current() {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Content-Length", strconv.Itoa(len(slot.jpeg)))
		_, _ = w.Write(slot.jpeg)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func obsThumbnailValidJPEG(p []byte) bool {
	if !bytes.HasSuffix(p, []byte{0xff, 0xd9}) {
		return false
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(p))
	return err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 1920 && cfg.Height <= 1920
}
