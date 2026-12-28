//go:build windows

package streamdeck

import (
	"chzzk-dock/internal/core"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The descriptor lives outside the served UI and is replaced on every app launch.
type deckDescriptor struct {
	Version  int    `json:"version"`
	PID      int    `json:"pid"`
	Port     int    `json:"port"`
	Instance string `json:"instance"`
	Secret   string `json:"secret"`
}

type DeckCommand struct {
	At              int64
	Action          string
	Groups          []string
	ChannelID       string
	AccountRevision string
	ProfileID       string
	Theme           string
	ExpectedTheme   string
	NewWindow       bool
	ID              string
	Mode            *uint32
	FollowGlobal    bool
	Enabled, Active *bool
	SlowSec         *int
}

type DeckBridge struct {
	descriptor deckDescriptor
	path       string
	key        [32]byte
	mu         sync.Mutex
	seen       map[string]int64
	run        func(context.Context, DeckCommand) any
}

func OpenDeckBridge(port int, run func(context.Context, DeckCommand) any) (*DeckBridge, error) {
	base, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return nil, err
	}
	return publishDeckBridge(filepath.Join(base, "ChzzkObsDock"), port, run)
}

func publishDeckBridge(dir string, port int, run func(context.Context, DeckCommand) any) (*DeckBridge, error) {
	if !core.ValidDockPort(port) {
		return nil, errors.New("invalid bound port")
	}
	b := &DeckBridge{path: filepath.Join(dir, "streamdeck-runtime.json"), seen: make(map[string]int64), run: run}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	if _, err := rand.Read(b.key[:]); err != nil {
		return nil, err
	}
	b.descriptor = deckDescriptor{1, os.Getpid(), port, hex.EncodeToString(id[:]), hex.EncodeToString(b.key[:])}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	tmp := b.path + "." + b.descriptor.Instance + ".tmp"
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return nil, err
	}
	attr := windows.SecurityAttributes{SecurityDescriptor: sd}
	attr.Length = uint32(unsafe.Sizeof(attr))
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, &attr, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), tmp)
	defer os.Remove(tmp)
	err = json.NewEncoder(f).Encode(b.descriptor)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, b.path); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *DeckBridge) Close() {
	if b == nil {
		return
	}
	raw, err := os.ReadFile(b.path)
	var d deckDescriptor
	if err == nil && json.Unmarshal(raw, &d) == nil && d.Instance == b.descriptor.Instance {
		_ = os.Remove(b.path)
	}
}

func (b *DeckBridge) mac(nonce string, raw []byte) []byte {
	h := hmac.New(sha256.New, b.key[:])
	h.Write([]byte(b.descriptor.Instance + "\n" + nonce + "\n"))
	h.Write(raw)
	return h.Sum(nil)
}

// Keep only the nonces that could still be accepted. Fail closed on saturation.
func (b *DeckBridge) fresh(nonce string, at int64) bool {
	now := time.Now().UnixMilli()
	if at < now-30000 || at > now+30000 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for n, expires := range b.seen {
		if expires < now {
			delete(b.seen, n)
		}
	}
	if _, ok := b.seen[nonce]; ok || len(b.seen) >= 256 {
		return false
	}
	b.seen[nonce] = at + 30000
	return true
}

func (b *DeckBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	nonce := r.Header.Get("X-Deck-Nonce")
	sig, _ := hex.DecodeString(r.Header.Get("X-Deck-Signature"))
	_, hexErr := hex.DecodeString(nonce)
	media, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	if ip != "127.0.0.1" || r.Host != "127.0.0.1:"+strconv.Itoa(b.descriptor.Port) || r.Method != "POST" || r.URL.RawQuery != "" ||
		r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || media != "application/json" ||
		r.Header.Get("X-Deck-Instance") != b.descriptor.Instance || hexErr != nil || len(nonce) != 32 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil || !hmac.Equal(sig, b.mac(nonce, raw)) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var cmd DeckCommand
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cmd) != nil || decoder.Decode(&struct{}{}) != io.EOF || !b.fresh(nonce, cmd.At) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	reply, err := json.Marshal(b.run(r.Context(), cmd))
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Deck-Signature", hex.EncodeToString(b.mac(nonce, reply)))
	_, _ = w.Write(reply)
}
