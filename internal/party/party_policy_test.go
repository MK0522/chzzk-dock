package party

import "testing"

func TestRemotePartyDonationPolicy(t *testing.T) {
	for _, tc := range []struct {
		state string
		can   bool
		block string
	}{
		{partyDonationOff, true, ""},
		{partyDonationConfirmed, true, ""},
		{partyDonationReview, false, "distribution_required"},
		{partyDonationRunning, false, "donation_end_required"},
		{partyDonationEmpty, false, "donation_end_required"},
		{"", false, "donation_end_required"},
	} {
		status := partyDonationStatus{State: tc.state}
		status.applyControls()
		if status.CanStart != tc.can || status.PartyEndBlock != tc.block {
			t.Fatalf("%q: %+v", tc.state, status)
		}
	}
	status := partyDonationStatus{State: partyDonationOff, StartLocked: true}
	status.applyControls()
	if status.CanStart {
		t.Fatal("already dispatched start was allowed")
	}
}

func TestRemotePartyDonationDerivesDraftRemainder(t *testing.T) {
	for _, tc := range []struct {
		first, last int
		auto, valid bool
	}{
		{420, 0, true, true},
		{1000, 0, true, true},
		{1001, 0, true, false},
		{420, 580, true, false},
		{420, 580, false, true},
		{420, 0, false, false},
	} {
		settings := PartyDonationStart{
			Mode: "SOLO_PLAY", Distribution: "FREE", Minimum: 1000, Message: 1000,
			MemberNos: []int64{1, 2}, Ranks: []partyDonationRank{{Rank: 1, Rate: tc.first}, {Rank: 2, Rate: tc.last}},
			AutoRemainder: tc.auto,
		}
		if err := settings.validate([]int64{1, 2}); (err == nil) != tc.valid {
			t.Fatalf("%+v: %v", tc, err)
		}
		if tc.valid && settings.Ranks[1].Rate != 1000-tc.first {
			t.Fatalf("%+v: incorrect remainder %d", tc, settings.Ranks[1].Rate)
		}
	}
}
