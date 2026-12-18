package core

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type CollabSettings struct {
	Enabled        bool              `json:"enabled"`
	Auto           bool              `json:"auto"`
	Manual         []CollabChannel   `json:"manual"`
	Box            int               `json:"box"`
	Whole          int               `json:"whole"`
	Colors         map[string]string `json:"colors"`
	Layout         string            `json:"layout"`
	LabelPlacement string            `json:"labelPlacement"`
	Lifetime       int               `json:"lifetime"`
	Glow           bool              `json:"glow"`
}

// Allow 199 manual entries with validated avatars, names, and 200 color preferences.
const CollabSettingsMaxBytes = 1 << 20

var collabChatColor = regexp.MustCompile(`^#[a-fA-F0-9]{6}$`)

func DefaultCollabSettings() CollabSettings {
	return CollabSettings{Layout: "A", Auto: true, Manual: []CollabChannel{}, Box: 18, Whole: 100, Colors: map[string]string{}, LabelPlacement: "inline", Lifetime: 120}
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
		s.Box < 0 || s.Box > 100 || s.Whole < 0 || s.Whole > 100 || len(s.Manual) > CollabMaxPartyMembers-1 ||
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
	return s, true
}

func SaveCollabSettings(path string, s CollabSettings) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".collab-chat-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false) // Local JSON file; long avatar query strings need no HTML escaping.
	err = enc.Encode(s)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func ValidCollabLayout(layout string) bool { return layout == "A" || layout == "B" || layout == "C" }
