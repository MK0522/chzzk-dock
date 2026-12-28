package party

import (
	"context"
	"io"
	"strings"
	"sync"
)

type partyMemberRaw struct {
	PartyMemberNo   int64  `json:"partyMemberNo"`
	Type            string `json:"type"`
	ChannelID       string `json:"channelId"`
	ChannelImageURL string `json:"channelImageUrl"`
	ChannelName     string `json:"channelName"`
	VerifiedMark    bool   `json:"verifiedMark"`
}

type PartyState struct {
	Code    int `json:"code"`
	Content struct {
		Participating bool `json:"participating"`
		Info          *struct {
			PartyNo     int64            `json:"partyNo"`
			PartyName   string           `json:"partyName"`
			Status      string           `json:"status"`
			IsHost      bool             `json:"isHost"`
			MemberCount int              `json:"memberCount"`
			Host        *partyMemberRaw  `json:"host"`
			Guests      []partyMemberRaw `json:"guests"`
		} `json:"info"`
	} `json:"content"`
}

type PartyMember struct {
	PartyMemberNo   int64  `json:"partyMemberNo"`
	ChannelID       string `json:"channelId"`
	ChannelImageURL string `json:"channelImageUrl"`
	ChannelName     string `json:"channelName"`
	VerifiedMark    bool   `json:"verifiedMark"`
	IsHost          bool   `json:"isHost"`
	IsMe            bool   `json:"isMe"`
	Live            bool   `json:"live,omitempty"`
	LiveLookup      string `json:"liveLookup,omitempty"`
}

type PartyRequest func(context.Context, string, string, io.Reader, string) (int, []byte, error)

var partyMutationsInFlight sync.Map

// BeginPartyMutation serializes start, exclusion and donations per channel. Dispatch markers also survive restarts.
func BeginPartyMutation(channel string) (func(), bool) {
	if _, busy := partyMutationsInFlight.LoadOrStore(channel, struct{}{}); busy {
		return nil, false
	}
	return func() { partyMutationsInFlight.Delete(channel) }, true
}

func (p *PartyState) HostedBy(channel string, partyNo int64) bool {
	if p == nil || !p.Content.Participating {
		return false
	}
	info := p.Content.Info
	return info != nil && info.PartyNo == partyNo && info.Host != nil && info.Host.ChannelID == channel
}

func (p *PartyState) ActiveHost(channel string, partyNo int64) bool {
	if !p.HostedBy(channel, partyNo) {
		return false
	}
	status := strings.TrimSpace(p.Content.Info.Status)
	return status != "" && !strings.EqualFold(status, "WAITING")
}

func (p *PartyState) Members(channel string) []PartyMember {
	info := p.Content.Info
	if info == nil {
		return []PartyMember{}
	}
	members := make([]PartyMember, 0, 1+len(info.Guests))
	add := func(m partyMemberRaw, host bool) {
		members = append(members, PartyMember{
			PartyMemberNo: m.PartyMemberNo, ChannelID: m.ChannelID,
			ChannelImageURL: m.ChannelImageURL, ChannelName: m.ChannelName,
			VerifiedMark: m.VerifiedMark, IsHost: host, IsMe: m.ChannelID == channel,
		})
	}
	if info.Host != nil {
		add(*info.Host, true)
	}
	for _, guest := range info.Guests {
		add(guest, false)
	}
	return members
}

type PartyEligibility struct {
	Members []partyMemberRaw `json:"availablePartyMemberList"`
}

// EligibleMembers may return zero members or no host. Only starting a donation requires a host and a guest.
func (p *PartyState) EligibleMembers(available PartyEligibility, validChannel func(string) bool) ([]PartyMember, bool) {
	info := p.Content.Info
	if info == nil || info.Host == nil || available.Members == nil {
		return nil, false
	}
	roster := make(map[string]int64, len(info.Guests)+1)
	roster[info.Host.ChannelID] = info.Host.PartyMemberNo
	for _, guest := range info.Guests {
		roster[guest.ChannelID] = guest.PartyMemberNo
	}
	seen := make(map[int64]bool, len(available.Members))
	members := make([]PartyMember, 0, len(available.Members))
	for _, m := range available.Members {
		host := m.ChannelID == info.Host.ChannelID
		if !validChannel(m.ChannelID) || m.PartyMemberNo <= 0 || seen[m.PartyMemberNo] ||
			roster[m.ChannelID] != m.PartyMemberNo ||
			(host && m.Type != "HOST") || (!host && m.Type != "GUEST") {
			return nil, false
		}
		delete(roster, m.ChannelID)
		seen[m.PartyMemberNo] = true
		members = append(members, PartyMember{
			PartyMemberNo: m.PartyMemberNo, ChannelID: m.ChannelID, ChannelName: m.ChannelName,
			IsHost: host, IsMe: host,
		})
	}
	return members, true
}
