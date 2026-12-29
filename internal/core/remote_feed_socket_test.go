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
