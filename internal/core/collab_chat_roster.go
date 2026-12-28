package core

import (
	"chzzk-dock/internal/party"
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
	PartyKey   string          `json:"partyKey"`
	Own        *CollabChannel  `json:"own"`
	Party      []CollabChannel `json:"party"`
	PartyKnown bool            `json:"partyKnown"`
	Notice     uint64          `json:"-"`
}

const CollabMaxPartyMembers = collabMaxChannels // CHZZK counts the host and all guests.

func CollectCollabPartyMembers(own string, members []party.PartyMember) []CollabChannel {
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
	RosterNotice       uint64             `json:"-"`
	AccountGeneration  uint64             `json:"accountGeneration,omitempty"`
	Enabled            bool               `json:"enabled"`
	Box                int                `json:"box"`
	Whole              int                `json:"whole"`
	Scale              int                `json:"scale"`
	TextColor          string             `json:"textColor,omitempty"`
	TextOutlineColor   string             `json:"textOutlineColor,omitempty"`
	TextOutlineWidth   float64            `json:"textOutlineWidth"`
	TextOpacity        int                `json:"textOpacity"`
	TextOutlineOpacity int                `json:"textOutlineOpacity"`
	TextShadowOpacity  int                `json:"textShadowOpacity"`
	OutlineOpacity     int                `json:"outlineOpacity"`
	GlowOpacity        int                `json:"glowOpacity"`
	Channels           []publicCollabPane `json:"channels"`
	Layout             string             `json:"layout"`
	LabelPlacement     string             `json:"labelPlacement"`
	Lifetime           int                `json:"lifetime"`
	ShowBadges         bool               `json:"showBadges"`
	Glow               bool               `json:"glow"`
}

func MakePublicCollabView(settings CollabSettings, roster CollabRoster) PublicCollabView {
	outlineWidth := 2.0
	if settings.TextOutlineWidth != nil {
		outlineWidth = *settings.TextOutlineWidth
	}
	view := PublicCollabView{ShowBadges: settings.ShowBadges, Layout: settings.Layout, Enabled: true, Box: settings.Box, Whole: settings.Whole, Scale: settings.Scale, TextColor: settings.TextColor, TextOutlineColor: settings.TextOutlineColor, TextOutlineWidth: outlineWidth, TextOpacity: settings.TextOpacity, TextOutlineOpacity: settings.TextOutlineOpacity, TextShadowOpacity: settings.TextShadowOpacity, OutlineOpacity: settings.OutlineOpacity, GlowOpacity: settings.GlowOpacity, Channels: []publicCollabPane{}, LabelPlacement: settings.LabelPlacement, Lifetime: settings.Lifetime, Glow: settings.Glow}
	if roster.Own == nil {
		return view
	}
	for _, row := range PlanCollabChannels(settings, roster).Rows {
		if row.Slot < 0 {
			continue
		}
		c := row.CollabChannel
		view.Channels = append(view.Channels, publicCollabPane{ID: c.ID, Name: c.Name, Mine: row.Kind == "own", Color: settings.Colors[c.ID]})
	}
	return view
}

// A negative slot means the row does not consume a receiver.
type CollabRow struct {
	CollabChannel
	Kind    string `json:"kind"`
	Slot    int    `json:"slot"`
	InParty bool   `json:"inParty"`
}

type CollabPlan struct {
	LiveParty map[string]bool `json:"liveParty"`
	Displaced string          `json:"displaced"`

	Rows       []CollabRow `json:"rows"`
	Active     int         `json:"active"`
	Waiting    int         `json:"waiting"`
	Limit      int         `json:"limit"`
	PartyKey   string      `json:"partyKey"`
	PartyKnown bool        `json:"partyKnown"`
	PartyCount int         `json:"partyCount"`
	Page       int         `json:"page"`
	Pages      int         `json:"pages"`
}

// PlanCollabChannels resolves priority and exclusions for both the editor and viewer.
func PlanCollabChannels(s CollabSettings, r CollabRoster) CollabPlan {
	p := CollabPlan{LiveParty: map[string]bool{}, Rows: []CollabRow{}, Limit: CollabMaxPartyMembers, PartyKey: r.PartyKey, PartyKnown: r.PartyKnown}
	excluded := map[string]bool{}
	if x := s.Exclusion; x != nil && x.Party == r.PartyKey {
		for _, id := range x.IDs {
			excluded[id] = true
		}
	}
	seen := map[string]int{}
	add := func(c CollabChannel, kind string) {
		c.ID = strings.ToLower(c.ID)
		if !ValidCollabChannelID(c.ID) {
			return
		}
		if i, ok := seen[c.ID]; ok {
			if kind == "party" {
				p.Rows[i].InParty = true
			}
			return
		}
		seen[c.ID] = len(p.Rows)
		slot := -1
		if kind == "party" && excluded[c.ID] {
			kind = "excluded"
		} else if r.Own != nil && p.Active < p.Limit {
			slot = p.Active
			p.Active++
		} else {
			p.Waiting++
		}
		if kind == "party" {
			p.PartyCount++
			if slot >= 0 {
				p.LiveParty[c.ID] = true
			}
			if slot == p.Limit-1 {
				p.Displaced = c.Name
			}
		}
		p.Rows = append(p.Rows, CollabRow{c, kind, slot, kind == "party" || kind == "excluded"})
	}
	if r.Own != nil {
		add(*r.Own, "own")
	}
	for _, c := range s.Manual {
		add(c, "manual")
	}
	if s.Auto {
		for _, c := range r.Party {
			add(c, "party")
		}
	}
	return p
}

func (p CollabPlan) PartyPage(page int) CollabPlan {
	const size = 10
	p.Pages = max(1, (p.PartyCount+size-1)/size)
	p.Page = max(0, min(page, p.Pages-1))
	rows := []CollabRow{}
	index := 0
	for _, row := range p.Rows {
		if row.Kind == "party" {
			index++
			if (index-1)/size != p.Page {
				continue
			}
		}
		rows = append(rows, row)
	}
	p.Rows = rows
	return p
}
