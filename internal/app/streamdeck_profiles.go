package app

import (
	"chzzk-dock/internal/streamdeck"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"chzzk-dock/internal/core"
)

type deckProfile struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl,omitempty"`
}

// Expose only the public image path, never a signed URL or a custom host.
var deckAvatarPattern = regexp.MustCompile(`^https://nng-phinf\.pstatic\.net/([A-Za-z0-9_-][A-Za-z0-9._-]*/)*[A-Za-z0-9_-][A-Za-z0-9._-]*\.(?i:jpe?g|png|webp|gif)$`)

func deckAvatarURL(raw string) string {
	if len(raw) > 1024 || !deckAvatarPattern.MatchString(raw) {
		return ""
	}
	return raw
}

type deckSavedProfile struct {
	deckProfile
	index int
	token core.SessionToken
}

type deckProfileCache struct {
	mu       sync.Mutex
	until    time.Time
	saved    []core.SessionToken
	profiles []deckSavedProfile
}

func deckProfileID(cid string) string {
	if !channelIdRegex.MatchString(cid) {
		return ""
	}
	sum := sha256.Sum256([]byte("chzzk-dock/profile/v1:" + cid))
	return hex.EncodeToString(sum[:16])
}

// Only this public channel identity is used for the opaque key; credentials stay in Go.
func (p *deckProfileCache) list(ctx context.Context, s *Server, cfg core.Config) []deckSavedProfile {
	if !p.mu.TryLock() {
		return nil
	}
	defer p.mu.Unlock()
	if slices.Equal(p.saved, cfg.Sessions) && time.Now().Before(p.until) {
		return p.profiles
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	entries := make([]deckSavedProfile, len(cfg.Sessions))
	unavailable := make([]bool, len(cfg.Sessions))
	var wg sync.WaitGroup
	for i, token := range cfg.Sessions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cid, name, avatar, code, _, ok := s.verifySessionUserStatusCtx(ctx, token.NidAut, token.NidSes)
			unavailable[i] = !ok && code != core.ErrAuthSessionExpired && code != core.ErrApiUnauthorized
			id := deckProfileID(cid)
			if !ok || id == "" {
				return
			}
			name = strings.TrimSpace(strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
					return -1
				}
				return r
			}, name))
			if runes := []rune(name); len(runes) > 48 {
				name = string(runes[:48])
			}
			if name == "" {
				name = "치지직 계정"
			}
			entries[i] = deckSavedProfile{deckProfile{ID: id, Name: name, AvatarURL: deckAvatarURL(avatar)}, i, token}
		}()
	}
	wg.Wait()
	if !slices.Equal(cfg.Sessions, core.LoadConfig().Sessions) {
		return nil
	}
	profiles := make([]deckSavedProfile, 0, len(entries))
	known := map[string]bool{}
	for _, entry := range entries {
		if entry.ID != "" && !known[entry.ID] {
			profiles = append(profiles, entry)
			known[entry.ID] = true
		}
	}
	ttl := 2 * time.Minute
	if slices.Contains(unavailable, true) {
		ttl = 10 * time.Second
	}
	p.saved, p.profiles, p.until = cfg.Sessions, profiles, time.Now().Add(ttl)
	return profiles
}

func (d *deckController) switchProfile(ctx context.Context, cid string, startRev uint64, cmd streamdeck.DeckCommand) string {
	s := d.srv
	if cid == "" {
		return "login_required"
	}
	if s.dockLoginPending() {
		return "busy"
	}
	if len(cmd.ProfileID) != 32 || cmd.ChannelID != cid {
		return "profile_unavailable"
	}
	cfg := core.LoadConfig()
	if len(cfg.Sessions) == 0 {
		return "login_required"
	}
	for _, p := range d.profiles.list(ctx, s, cfg) {
		if p.ID != cmd.ProfileID {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		next, _, _, _, _, ok := s.verifySessionUserStatusCtx(ctx, p.token.NidAut, p.token.NidSes)
		cancel()
		if !ok || deckProfileID(next) != p.ID {
			d.profiles.mu.Lock()
			d.profiles.until = time.Time{}
			d.profiles.mu.Unlock()
			return "profile_unavailable"
		}
		s.dockAccountMu.Lock()
		defer s.dockAccountMu.Unlock()
		if s.dockLoginPending() {
			return "busy"
		}
		curCfg := core.LoadConfig()
		_, curRev := s.dockAccountSnapshot()
		if curRev != startRev || len(curCfg.Sessions) == 0 || curCfg.Sessions[0] != cfg.Sessions[0] {
			return "channel_changed"
		}
		if p.index == 0 {
			return ""
		}
		if !core.SwitchSession(p.index, &[2]core.SessionToken{curCfg.Sessions[0], p.token}) {
			return "profile_unavailable"
		}
		active := core.LoadConfig()
		if active.NidAut != p.token.NidAut || active.NidSes != p.token.NidSes {
			s.applyDockSessionChange("")
			return "unconfirmed"
		}
		s.applyDockSessionChange(next)
		return ""
	}
	return "profile_unavailable"
}
