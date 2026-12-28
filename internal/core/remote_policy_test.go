package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"
)

func TestRemoteMissionPolicyStaleActionDoesNotMutate(t *testing.T) {
	const feed = `{"newsFeedType":"DONATION_MISSION_SUGGESTION","missionDonation":{"missionDonationId":9007199254740993,"status":"PENDING","missionEndTime":"2099-01-01T12:00:00+09:00"}}`
	feeds := []json.RawMessage{json.RawMessage(feed)}
	AddRemoteMissionActions(feeds)
	var decorated struct {
		Mission RemoteMission             `json:"missionDonation"`
		Actions RemoteMissionActionWindow `json:"dockMissionActions"`
	}
	if err := json.Unmarshal(feeds[0], &decorated); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(decorated.Actions.Actions, []string{"approve", "reject"}) || string(decorated.Mission.ID) != "9007199254740993" {
		t.Fatalf("unexpected rewritten feed: %s", feeds[0])
	}

	calls := 0
	request := func(_ context.Context, method, _ string, _ io.Reader, _ string) (int, []byte, error) {
		calls++
		if method != "GET" {
			t.Fatalf("stale feed caused mutation: %s", method)
		}
		return http.StatusOK, []byte(`{"code":200,"content":{"missionDonationId":9007199254740993,"status":"EXPIRED"}}`), nil
	}
	_, status, _ := ActOnMission(context.Background(), "channel", "approve", decorated.Mission.ID, request, func() bool { return true })
	if status != http.StatusConflict || calls != 1 {
		t.Fatalf("status=%d calls=%d", status, calls)
	}
}

func TestRemoteMissionPolicyFallbackAndDeadline(t *testing.T) {
	feeds := []json.RawMessage{json.RawMessage(`{"newsFeedType":"DONATION_MISSION_SUGGESTION","extraJson":"{\"missionDonation\":{\"missionDonationId\":\"id\",\"status\":\"APPROVED\",\"missionEndTime\":\"2000-01-01 12:00:00\"}}"}`)}
	AddRemoteMissionActions(feeds)
	var decorated struct {
		Actions RemoteMissionActionWindow `json:"dockMissionActions"`
	}
	if err := json.Unmarshal(feeds[0], &decorated); err != nil {
		t.Fatal(err)
	}
	want := RemoteMission{ID: json.RawMessage(`"id"`), Status: "APPROVED", End: json.RawMessage(`"2000-01-01 12:00:00"`)}
	if !slices.Equal(decorated.Actions.Actions, []string{"succeed", "fail"}) ||
		!slices.Equal(decorated.Actions.AfterDeadline, []string{"fail"}) ||
		decorated.Actions.DeadlineMS != want.ActionWindow().DeadlineMS || want.allows("succeed") || !want.allows("fail") {
		t.Fatalf("invalid shared deadline: %+v", decorated.Actions)
	}
}
