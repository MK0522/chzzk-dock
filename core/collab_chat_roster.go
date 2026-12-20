package core

import (
	"net/url"
	"strings"
)

// ValidCollabChannelID accepts a channel reference from the UI or upstream.
// The native reader only receives normalized lowercase IDs in the public view.
func ValidCollabChannelID(id string) bool { return collabChannelID.MatchString(strings.ToLower(id)) }

type CollabChannel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Avatar    string `json:"avatar,omitempty"`
	Followers *int   `json:"followers,omitempty"`
}

func CollabQueryID(input string) string {
	if ValidCollabChannelID(input) {
		return strings.ToLower(input)
	}
	u, err := url.Parse(input)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "chzzk.naver.com") || u.User != nil || u.Opaque != "" {
		return ""
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	p := strings.TrimPrefix(path, "/")
	p = strings.TrimPrefix(p, "live/")
	if ValidCollabChannelID(p) {
		return strings.ToLower(p)
	}
	return ""
}

func CollabAvatar(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	if !strings.HasSuffix(h, ".pstatic.net") && !strings.HasSuffix(h, ".naver.net") {
		return ""
	}
	return u.String()
}

type CollabRoster struct {
	Own        *CollabChannel  `json:"own"`
	Party      []CollabChannel `json:"party"`
	PartyKnown bool            `json:"partyKnown"`
	Notice     uint64          `json:"-"`
}

const CollabMaxPartyMembers = collabMaxChannels // CHZZK counts the host and all guests.

func CollectCollabPartyMembers(own string, members []PartyMember) []CollabChannel {
	const otherSlots = CollabMaxPartyMembers - 1 // Our own account fills the remaining slot.
	out := make([]CollabChannel, 0, min(otherSlots, len(members)))
	seen := map[string]bool{own: true}
	for _, member := range members {
		id := strings.ToLower(member.ChannelID)
		if !ValidCollabChannelID(id) || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, CollabChannel{ID: id, Name: member.ChannelName, Avatar: CollabAvatar(member.ChannelImageURL)})
		if len(out) == otherSlots {
			break
		}
	}
	return out
}

type publicCollabPane struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Mine  bool   `json:"mine"`
	Color string `json:"color,omitempty"`
}
type PublicCollabView struct {
	RosterNotice      uint64             `json:"-"`
	AccountGeneration uint64             `json:"accountGeneration,omitempty"`
	Enabled           bool               `json:"enabled"`
	Box               int                `json:"box"`
	Whole             int                `json:"whole"`
	Channels          []publicCollabPane `json:"channels"`
	Layout            string             `json:"layout"`
	LabelPlacement    string             `json:"labelPlacement"`
	Lifetime          int                `json:"lifetime"`
	Glow              bool               `json:"glow"`
}

func MakePublicCollabView(settings CollabSettings, roster CollabRoster) PublicCollabView {
	view := PublicCollabView{Layout: settings.Layout, Enabled: true, Box: settings.Box, Whole: settings.Whole, Channels: []publicCollabPane{}, LabelPlacement: settings.LabelPlacement, Lifetime: settings.Lifetime, Glow: settings.Glow}
	if roster.Own == nil {
		return view
	}
	seen := map[string]bool{}
	add := func(c CollabChannel, mine bool) {
		c.ID = strings.ToLower(c.ID)
		if seen[c.ID] || len(view.Channels) >= CollabMaxPartyMembers || !ValidCollabChannelID(c.ID) {
			return
		}
		seen[c.ID] = true
		view.Channels = append(view.Channels, publicCollabPane{ID: c.ID, Name: c.Name, Mine: mine, Color: settings.Colors[c.ID]})
	}
	add(*roster.Own, true)
	for _, c := range settings.Manual {
		add(c, false)
	}
	if settings.Auto {
		for _, c := range roster.Party {
			add(c, false)
		}
	}
	return view
}
