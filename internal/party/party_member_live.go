package party

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

type partyMemberLiveRecord struct {
	live               bool
	refreshAt, expires time.Time
}

var partyMemberLive = struct {
	sync.Mutex
	records  map[string]partyMemberLiveRecord
	inFlight map[string]string
}{records: make(map[string]partyMemberLiveRecord), inFlight: make(map[string]string)}

var partyLiveSlots = make(chan struct{}, 2)

// A pending lookup is shared across docks. Only its opaque key and the confirmed result go over SSE.
func ApplyPartyMemberLive(members []PartyMember, validChannel func(string) bool, fetch func(context.Context, string) (string, error), publish func(string, bool)) {
	now := time.Now()
	partyMemberLive.Lock()
	defer partyMemberLive.Unlock()
	for channel, result := range partyMemberLive.records {
		if !now.Before(result.expires) {
			delete(partyMemberLive.records, channel)
		}
	}
	for i := range members {
		members[i].Live, members[i].LiveLookup = false, ""
		channel := members[i].ChannelID
		if members[i].PartyMemberNo <= 0 || !validChannel(channel) {
			continue
		}
		if result, ok := partyMemberLive.records[channel]; ok {
			members[i].Live = result.live
			if now.Before(result.refreshAt) {
				continue
			}
		}
		if key := partyMemberLive.inFlight[channel]; key != "" {
			members[i].LiveLookup = key
			continue
		}
		if len(partyMemberLive.inFlight) >= 32 {
			continue
		}
		var nonce [12]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			continue
		}
		key := hex.EncodeToString(nonce[:])
		partyMemberLive.inFlight[channel] = key
		members[i].LiveLookup = key
		go func() {
			partyLiveSlots <- struct{}{}
			live, confirmed := readPartyMemberLive(channel, fetch)
			<-partyLiveSlots
			if confirmed && publish != nil {
				publish(key, live)
			}
		}()
	}
}

func readPartyMemberLive(channel string, fetch func(context.Context, string) (string, error)) (live, confirmed bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	status, err := fetch(ctx, channel)
	partyMemberLive.Lock()
	defer partyMemberLive.Unlock()
	delete(partyMemberLive.inFlight, channel)

	now := time.Now()
	status = strings.ToUpper(strings.TrimSpace(status))
	if err == nil && (status == "OPEN" || status == "CLOSE" || status == "CLOSED") {
		refresh := now.Add(45 * time.Second)
		partyMemberLive.records[channel] = partyMemberLiveRecord{live: status == "OPEN", refreshAt: refresh, expires: refresh.Add(30 * time.Second)}
		return status == "OPEN", true
	}
	// A failed refresh can delay the next attempt, but must never extend a confirmed live ring.
	previous := partyMemberLive.records[channel]
	if previous.live && now.Before(previous.expires) {
		previous.refreshAt = now.Add(10 * time.Second)
		partyMemberLive.records[channel] = previous
		return false, false
	}
	retry := now.Add(20 * time.Second)
	partyMemberLive.records[channel] = partyMemberLiveRecord{refreshAt: retry, expires: retry}
	return false, false
}
