package main

import (
	"context"
	"strings"
	"sync"
	"time"
)

type partyMemberLiveRecord struct {
	live    bool
	expires time.Time
}

var partyMemberLive = struct {
	sync.Mutex
	records  map[string]partyMemberLiveRecord
	inFlight map[string]bool
}{records: make(map[string]partyMemberLiveRecord), inFlight: make(map[string]bool)}

// Only add a ring for a recent positive public status. Limit global concurrency
// and let the next existing roster poll read completed results.
func applyPartyMemberLive(members []CleanPartyMember) {
	now := time.Now()
	partyMemberLive.Lock()
	defer partyMemberLive.Unlock()
	for channel, result := range partyMemberLive.records {
		if !now.Before(result.expires) {
			delete(partyMemberLive.records, channel)
		}
	}
	for i := range members {
		channel := members[i].ChannelID
		if !channelIdRegex.MatchString(channel) || members[i].PartyMemberNo <= 0 {
			continue
		}
		if result, ok := partyMemberLive.records[channel]; ok {
			members[i].Live = result.live
			continue
		}
		if partyMemberLive.inFlight[channel] || len(partyMemberLive.inFlight) >= 2 {
			continue
		}
		partyMemberLive.inFlight[channel] = true
		go readPartyMemberLive(channel)
	}
}

func readPartyMemberLive(channel string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	status, err := fetchLiveStatusWithCtx(ctx, channel)
	live := err == nil && status != nil && strings.EqualFold(status.Status, "OPEN")
	ttl := 45 * time.Second
	if err != nil || status == nil || status.Status == "" {
		ttl = 20 * time.Second
	}
	partyMemberLive.Lock()
	defer partyMemberLive.Unlock()
	delete(partyMemberLive.inFlight, channel)
	partyMemberLive.records[channel] = partyMemberLiveRecord{live: live, expires: time.Now().Add(ttl)}
}
