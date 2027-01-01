package core

import (
	"encoding/json"
	"testing"
)

func TestRemoteSocketURLValidation(t *testing.T) {
	for _, valid := range []string{
		"https://chzzk.naver.com/ns",
		"wss://studio.chzzk.naver.com/ns?token=1",
		"wss://ssio1.nchat.naver.com:443/ns",
	} {
		if RemoteSocketURL(valid) == nil {
			t.Errorf("expected valid socket URL: %s", valid)
		}
	}
	for _, invalid := range []string{
		"http://chzzk.naver.com/ns",
		"wss://user:pass@chzzk.naver.com/ns",
		"wss://chzzk.naver.com:8443/ns",
		"wss://evil.example.invalid/ns",
	} {
		if RemoteSocketURL(invalid) != nil {
			t.Errorf("expected invalid socket URL to be rejected: %s", invalid)
		}
	}
}

func TestRemoteFeedPacketFiltering(t *testing.T) {
	anon := `42["donation",{"newsFeedNo":1,"newsFeedType":"DONATION","anonymous":true,"user":{"nickname":"SecretDonor"},"extraJson":"{\"payAmount\":5000,\"donationText\":\"hi\"}","nested":{"x":1}}]`
	kind, payload := RemoteFeedPacket(anon)
	if kind != "donation" {
		t.Fatalf("kind=%q, want donation", kind)
	}
	var out map[string]any
	if err := json.Unmarshal(payload, &out); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if _, exists := out["user"]; exists {
		t.Fatalf("anonymous donor leaked user field: %v", out)
	}
	if _, exists := out["nested"]; exists {
		t.Fatalf("unexpected nested object kept: %v", out)
	}
	if out["payAmount"] != float64(5000) || out["donationText"] != "hi" {
		t.Fatalf("extraJson fields not flattened: %v", out)
	}

	named := `42["donation",{"newsFeedNo":2,"newsFeedType":"DONATION","anonymous":false,"user":{"nickname":"Visible","secretId":"x"}}]`
	_, payload = RemoteFeedPacket(named)
	out = nil
	_ = json.Unmarshal(payload, &out)
	userMap, ok := out["user"].(map[string]any)
	if !ok || userMap["nickname"] != "Visible" || len(userMap) != 1 {
		t.Fatalf("expected user to keep only nickname, got %v", out["user"])
	}
	if kind, _ := RemoteFeedPacket(`42["donationControl",{}]`); kind != "state" {
		t.Fatalf("donationControl kind=%q, want state", kind)
	}
	if kind, _ := RemoteFeedPacket(`42["unknownEvent",{}]`); kind != "" {
		t.Fatalf("unknown event kind=%q, want empty", kind)
	}
}

func TestFeverFeedFiltering(t *testing.T) {
	kind, data := RemoteFeedPacket(`42["fevertimeNewsFeed",{"newsFeedType":"FEVERTIME_ENDED","newsFeedNo":12,"extraJson":"{\"currentLevel\":2,\"participantCount\":5,\"leader\":{\"nickname\":\"Test\",\"secret\":\"hidden\"},\"secret\":\"hidden\"}"}]`)
	if kind != "fevertimeNewsFeed" {
		t.Fatalf("kind=%s", kind)
	}
	var v map[string]any
	if json.Unmarshal(data, &v) != nil || v["currentLevel"] != float64(2) || v["participantCount"] != float64(5) {
		t.Fatalf("invalid data: %s", data)
	}
	if leader, ok := v["leader"].(map[string]any); !ok || len(leader) != 1 || leader["nickname"] != "Test" || v["secret"] != nil {
		t.Fatal("unexpected leader or extra fields")
	}
	if kind, _ := RemoteFeedPacket(`42["studioMessage",{"type":"FEVERTIME"}]`); kind != "fever-state" {
		t.Fatal("missing state event")
	}
	if kind, _ := RemoteFeedPacket(`42["studioMessage",{"type":"OTHER"}]`); kind != "" {
		t.Fatal("unrelated state event")
	}
}
func TestFeverAlertPush(t *testing.T) {
	kind, raw := RemoteFeedPacket(`42["donationSetting",{"donationType":"FEVERTIME","activationAlertActive":false,"levelAchievedAlertActive":null,"alertVolume":52,"secret":"hidden"}]`)
	var v map[string]any
	if kind != "fever-alert" || json.Unmarshal(raw, &v) != nil || v["activationAlertActive"] != false || v["alertVolume"] != float64(52) || v["levelAchievedAlertActive"] != nil || v["secret"] != nil {
		t.Fatal("unexpected fever alert payload")
	}
	if kind, _ := RemoteFeedPacket(`42["donationSetting",{"donationType":"FEVERTIME","alertVolume":101}]`); kind != "" {
		t.Fatal("invalid alert value forwarded")
	}
	if kind, _ := RemoteFeedPacket(`42["donationSetting",{"donationType":"CHAT"}]`); kind != "state" {
		t.Fatal("existing generic settings path changed")
	}
}

func TestFeverHistoryDisplayOnly(t *testing.T) {
	feeds := []json.RawMessage{json.RawMessage(`{"newsFeedType":"FEVERTIME_ENDED","newsFeedNo":999,"extraJson":"{\"currentLevel\":3,\"leader\":{\"nickname\":\"Synthetic\",\"secret\":\"hidden\"}}","private":"hidden"}`), json.RawMessage(`{"newsFeedType":"DONATION","other":"unchanged"}`)}
	other := string(feeds[1])
	FilterFeverHistory(feeds)
	var first map[string]any
	if json.Unmarshal(feeds[0], &first) != nil || first["currentLevel"] != float64(3) || first["private"] != nil || first["extraJson"] != nil || string(feeds[1]) != other {
		t.Fatal("history filter mismatch")
	}
}
