package core

import (
	"chzzk-dock/internal/party"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type RemoteMission struct {
	ID      json.RawMessage `json:"missionDonationId"`
	Status  string          `json:"status"`
	Success *bool           `json:"success,omitempty"`
	End     json.RawMessage `json:"missionEndTime,omitempty"`
}

func missionKey(raw json.RawMessage) string {
	var key string
	if json.Unmarshal(raw, &key) != nil {
		if id, err := strconv.ParseInt(string(raw), 10, 64); err == nil && id > 0 {
			return string(raw)
		}
		return ""
	}
	key = strings.TrimSpace(key)
	if key == "." || key == ".." || strings.ContainsAny(key, "/\\") {
		return ""
	}
	return key
}

type RemoteMissionActionWindow struct {
	Actions       []string `json:"actions"`
	AfterDeadline []string `json:"afterDeadline,omitempty"`
	DeadlineMS    int64    `json:"deadlineMs,omitempty"`
}

func (m RemoteMission) ActionWindow() RemoteMissionActionWindow {
	expiry := strings.TrimSpace(strings.Trim(string(m.End), "\""))
	end, err := time.Parse(time.RFC3339Nano, expiry)
	if err != nil {
		if ms, e := strconv.ParseInt(expiry, 10, 64); e == nil && ms > 0 {
			end = time.UnixMilli(ms)
		} else {
			end, _ = time.ParseInLocation("2006-01-02 15:04:05", strings.Replace(expiry, "T", " ", 1), time.FixedZone("KST", 9*3600))
		}
	}
	switch strings.ToUpper(m.Status) {
	case "PENDING":
		if !end.IsZero() {
			return RemoteMissionActionWindow{Actions: []string{"approve", "reject"}, DeadlineMS: end.UnixMilli()}
		}
	case "APPROVED":
		// Studio allows success for another 30 seconds after the countdown.
		if !end.IsZero() {
			return RemoteMissionActionWindow{Actions: []string{"succeed", "fail"}, AfterDeadline: []string{"fail"}, DeadlineMS: end.Add(30 * time.Second).UnixMilli()}
		}
		return RemoteMissionActionWindow{Actions: []string{"fail"}}
	case "EXPIRED":
		return RemoteMissionActionWindow{Actions: []string{"fail"}}
	}
	return RemoteMissionActionWindow{}
}

func (m RemoteMission) allows(action string) bool {
	window := m.ActionWindow()
	actions := window.Actions
	if window.DeadlineMS > 0 && time.Now().UnixMilli() >= window.DeadlineMS {
		actions = window.AfterDeadline
	}
	for _, allowed := range actions {
		if allowed == action {
			return true
		}
	}
	return false
}

// AddRemoteMissionActions preserves feed fields, including numeric IDs (no float
// round-trip), and publishes the same action policy used by the fresh mutation.
func AddRemoteMissionActions(feeds []json.RawMessage) {
	for i, raw := range feeds {
		var kind struct {
			Type string `json:"newsFeedType"`
		}
		if json.Unmarshal(raw, &kind) != nil || kind.Type != "DONATION_MISSION_SUGGESTION" {
			continue
		}
		var item map[string]json.RawMessage
		if json.Unmarshal(raw, &item) != nil || item == nil {
			continue
		}
		md := item["missionDonation"]
		if len(md) == 0 || string(md) == "null" {
			var extra string
			var parsed struct {
				Mission json.RawMessage `json:"missionDonation"`
			}
			if json.Unmarshal(item["extraJson"], &extra) == nil && json.Unmarshal([]byte(extra), &parsed) == nil {
				md = parsed.Mission
			}
		}
		var mission RemoteMission
		window := RemoteMissionActionWindow{}
		if json.Unmarshal(md, &mission) == nil && missionKey(mission.ID) != "" {
			window = mission.ActionWindow()
		}
		item["dockMissionActions"], _ = json.Marshal(window)
		if annotated, err := json.Marshal(item); err == nil {
			feeds[i] = annotated
		}
	}
}

// Re-read the specific mission after confirmation; a feed entry may already be stale.
func ActOnMission(ctx context.Context, channel, action string, rawID json.RawMessage, request party.PartyRequest, current func() bool) (RemoteMission, int, string) {
	var empty RemoteMission
	id := missionKey(rawID)
	if id == "" {
		return empty, http.StatusBadRequest, "미션 ID를 확인해 주세요."
	}
	base := "/manage/v1/channels/" + channel + "/donations/"
	type reply struct {
		Code    int           `json:"code"`
		Mission RemoteMission `json:"content"`
	}
	var before reply
	status, data, err := request(ctx, http.MethodGet, base+"missions/"+url.PathEscape(id), nil, "")
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &before) != nil || before.Code != http.StatusOK {
		return empty, http.StatusBadGateway, "최신 미션을 확인하지 못해 처리하지 않았습니다."
	}
	mission := before.Mission
	if !current() || missionKey(mission.ID) != id || !mission.allows(action) {
		return empty, http.StatusConflict, "채널이나 미션 상태가 달라졌습니다. 목록을 다시 확인해 주세요."
	}
	path := base + "mission/" + action
	var reader io.Reader
	contentType := ""
	if action == "approve" || action == "reject" {
		body, _ := json.Marshal(map[string]json.RawMessage{"missionDonationId": mission.ID})
		reader = bytes.NewReader(body)
		contentType = "application/json"
	} else {
		path += "?missionDonationId=" + url.QueryEscape(id)
	}
	status, data, err = request(ctx, http.MethodPut, path, reader, contentType)
	var after struct {
		Code    int
		Content json.RawMessage
	}
	const unknown = "처리 결과를 확인하지 못했습니다. 다시 누르기 전에 공식 리모컨에서 확인해 주세요."
	if err != nil || !current() {
		return empty, http.StatusBadGateway, unknown
	}
	if action == "reject" {
		if !ManagementActionOK(status, data) {
			return empty, http.StatusBadGateway, unknown
		}
		// Studio checks only the response code for rejection.
		return RemoteMission{Status: "REJECTED"}, http.StatusOK, ""
	}
	if status != http.StatusOK || json.Unmarshal(data, &after) != nil || after.Code != http.StatusOK {
		return empty, http.StatusBadGateway, unknown
	}
	var result RemoteMission
	if json.Unmarshal(after.Content, &result) != nil {
		return empty, http.StatusBadGateway, unknown
	}
	if len(result.ID) > 0 && missionKey(result.ID) != id {
		return empty, http.StatusBadGateway, unknown
	}
	result.Status = strings.ToUpper(result.Status)
	switch action {
	case "approve":
		if result.Status == "" && len(result.End) > 0 && string(result.End) != "null" {
			result.Status = "APPROVED"
		}
		if result.Status != "APPROVED" {
			return empty, http.StatusBadGateway, unknown
		}
	default:
		if result.Status != "COMPLETED" || result.Success == nil {
			return empty, http.StatusBadGateway, unknown
		}
	}
	return result, http.StatusOK, ""
}
