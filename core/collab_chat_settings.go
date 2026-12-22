package core

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
)

type CollabExclusion struct {
	Party string   `json:"party"`
	IDs   []string `json:"ids"`
}

type CollabSettings struct {
	Exclusion          *CollabExclusion  `json:"exclusion"`
	Enabled            bool              `json:"enabled"`
	Auto               bool              `json:"auto"`
	Manual             []CollabChannel   `json:"manual"`
	Box                int               `json:"box"`
	Whole              int               `json:"whole"`
	Scale              int               `json:"scale"`
	TextColor          string            `json:"textColor,omitempty"`
	TextOutlineColor   string            `json:"textOutlineColor,omitempty"`
	TextOutlineWidth   *float64          `json:"textOutlineWidth,omitempty"`
	TextOpacity        int               `json:"textOpacity"`
	TextOutlineOpacity int               `json:"textOutlineOpacity"`
	TextShadowOpacity  int               `json:"textShadowOpacity"`
	OutlineOpacity     int               `json:"outlineOpacity"`
	GlowOpacity        int               `json:"glowOpacity"`
	Colors             map[string]string `json:"colors"`
	Layout             string            `json:"layout"`
	LabelPlacement     string            `json:"labelPlacement"`
	Lifetime           int               `json:"lifetime"`
	ShowBadges         bool              `json:"showBadges"`
	Glow               bool              `json:"glow"`
}

// Allow 199 manual entries with validated avatars, names, and 200 color preferences.
const CollabSettingsMaxBytes = 1 << 20

var collabChatColor = regexp.MustCompile(`^#[a-fA-F0-9]{6}$`)

func DefaultCollabSettings() CollabSettings {
	w := 2.0
	return CollabSettings{ShowBadges: true, Layout: "A", Auto: true, Manual: []CollabChannel{}, Box: 18, Whole: 100, Scale: 100, TextColor: "#edf2f4", TextOutlineColor: "#05080a", TextOutlineWidth: &w, Colors: map[string]string{}, LabelPlacement: "inline", Lifetime: 0}
}

func LoadCollabSettings(path string) CollabSettings {
	defaults := DefaultCollabSettings()
	f, err := os.Open(path)
	if err != nil {
		return defaults
	}
	defer f.Close()
	settings, ok := DecodeCollabSettings(io.LimitReader(f, CollabSettingsMaxBytes))
	if !ok {
		return defaults
	}
	return settings
}

func DecodeCollabSettings(r io.Reader) (CollabSettings, bool) {
	s := DefaultCollabSettings()
	dec := json.NewDecoder(r)
	if dec.Decode(&s) != nil || dec.Decode(new(any)) != io.EOF ||
		!ValidCollabLayout(s.Layout) ||
		s.Box < 0 || s.Box > 100 || s.Whole < 0 || s.Whole > 100 || s.Scale < 80 || s.Scale > 170 ||
		s.TextOpacity < 0 || s.TextOpacity > 100 || s.TextOutlineOpacity < 0 || s.TextOutlineOpacity > 100 ||
		s.TextShadowOpacity < 0 || s.TextShadowOpacity > 100 || s.OutlineOpacity < 0 || s.OutlineOpacity > 100 ||
		s.GlowOpacity < 0 || s.GlowOpacity > 100 ||
		(s.TextOutlineWidth != nil && (*s.TextOutlineWidth < 0 || *s.TextOutlineWidth > 4)) || len(s.Manual) > CollabMaxPartyMembers-1 ||
		(s.Lifetime != 0 && (s.Lifetime < 5 || s.Lifetime > 600)) ||
		(s.LabelPlacement != "hidden" && s.LabelPlacement != "inline" && s.LabelPlacement != "above") || len(s.Colors) > CollabMaxPartyMembers {
		return s, false
	}
	manual := []CollabChannel{}
	seen := map[string]bool{}
	for _, c := range s.Manual {
		c.ID = strings.ToLower(c.ID)
		if !ValidCollabChannelID(c.ID) || seen[c.ID] || len(c.Name) > 480 {
			continue
		}
		if len(c.Avatar) > 2048 {
			c.Avatar = ""
		} else {
			c.Avatar = CollabAvatar(c.Avatar)
		}
		if c.Followers != nil && *c.Followers < 0 {
			c.Followers = nil
		}
		seen[c.ID] = true
		manual = append(manual, c)
	}
	s.Manual = manual
	if !s.Auto {
		s.Exclusion = nil
	}
	if x := s.Exclusion; x != nil {
		if len(x.Party) > 64 || x.Party == "" || len(x.IDs) > CollabMaxPartyMembers {
			return s, false
		}
		ids := []string{}
		for _, id := range x.IDs {
			id = strings.ToLower(id)
			if !ValidCollabChannelID(id) {
				return s, false
			}
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
		x.IDs = ids
		if len(ids) == 0 {
			s.Exclusion = nil
		}
	}
	colors := make(map[string]string, len(s.Colors))
	for id, color := range s.Colors {
		if !ValidCollabChannelID(id) || !collabChatColor.MatchString(color) {
			return s, false
		}
		id = strings.ToLower(id)
		if _, exists := colors[id]; exists {
			return s, false
		}
		colors[id] = strings.ToLower(color)
	}
	s.Colors = colors
	for _, pair := range []struct {
		dst *string
		def string
	}{{&s.TextColor, "#edf2f4"}, {&s.TextOutlineColor, "#05080a"}} {
		if *pair.dst == "" {
			*pair.dst = pair.def
		} else if !collabChatColor.MatchString(*pair.dst) {
			return s, false
		} else {
			*pair.dst = strings.ToLower(*pair.dst)
		}
	}
	if s.TextOutlineWidth == nil {
		w := 2.0
		s.TextOutlineWidth = &w
	}
	return s, true
}

func SaveCollabSettings(path string, s CollabSettings) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // Local JSON file; long avatar query strings need no HTML escaping.
	if err := enc.Encode(s); err != nil {
		return err
	}
	return writeFileAtomic(path, buf.Bytes(), ".collab-chat-settings-*")
}

func ValidCollabLayout(layout string) bool { return layout == "A" || layout == "B" || layout == "C" }
