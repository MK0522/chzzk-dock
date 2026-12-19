package core

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
)

const (
	ManageChatMode        = "/live-setting/chat-mode"
	ManageDonationPause   = "/donations/pause-active"
	ManageDonationCommand = "/donations/command"
)

func ManagementPath(channel, resource string) string {
	return "/manage/v1/channels/" + channel + resource
}

type ChatModeFields struct {
	ChatEmojiMode   *bool `json:"chatEmojiMode,omitempty"`
	ChatSlowModeSec *int  `json:"chatSlowModeSec,omitempty"`
}

func (m ChatModeFields) Complete() bool {
	return m.ChatEmojiMode != nil && m.ChatSlowModeSec != nil
}

type DonationPauseFields struct {
	Active *bool `json:"active,omitempty"`
}

// CommandBlockReason is shared by the dock and Stream Deck. An unknown pause
// status must never be treated as permission to send a command.
func (s DonationPauseFields) CommandBlockReason() string {
	if s.Active == nil {
		return "unknown_state"
	}
	if *s.Active {
		return "paused"
	}
	return ""
}

type DonationCommandFields struct {
	Command    string `json:"command"`
	DonationID string `json:"donationId,omitempty"`
	NewsFeedNo any    `json:"newsFeedNo,omitempty"`
}

func RequestManagementJSON(ctx context.Context, request PartyRequest, method, path string, body []byte) (int, []byte, error) {
	if len(body) == 0 {
		return request(ctx, method, path, nil, "")
	}
	return request(ctx, method, path, bytes.NewReader(body), "application/json")
}

// The remote controls require both HTTP 200 and the management response's code 200.
// The old web chat settings only use the HTTP status and decode content directly.
func ManagementContent(data []byte) (json.RawMessage, bool) {
	var envelope struct {
		Code    int
		Content json.RawMessage
	}
	ok := json.Unmarshal(data, &envelope) == nil && envelope.Code == http.StatusOK
	return envelope.Content, ok
}
