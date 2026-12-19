package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"

	"chzzk-dock/core"
)

// 채팅 참여 권한(live-setting/chat)과 시청자에게 표시할 규칙은 별개다.
const (
	chatGuidelines = "chat-rules"
	chatWords      = "chats/prohibit-words"
)

type wordValue struct {
	Word  string `json:"prohibitWord"`
	Match string `json:"matchType"`
}
type chatWord struct {
	ID int64 `json:"prohibitWordNo"`
	wordValue
}
type policyContent struct {
	Channel string     `json:"channelId,omitempty"`
	Rule    *string    `json:"rule,omitempty"`
	Words   []chatWord `json:"prohibitWordList"`
}
type policyEdit struct {
	Rule     *string `json:"rule"`
	Previous *string `json:"previous"`
	wordValue
	IDs []int64 `json:"prohibitWordNoList"`
}

func validWord(v wordValue) bool {
	return strings.TrimSpace(v.Word) != "" && (v.Match == "EXACT" || v.Match == "LIKE") && len(utf16.Encode([]rune(v.Word))) <= 100
}

func readPolicy(r *http.Request, request core.PartyRequest, path, kind, cid string) (policyContent, bool) {
	status, data, err := request(r.Context(), http.MethodGet, path, nil, "")
	var result struct {
		Code    int           `json:"code"`
		Content policyContent `json:"content"`
	}
	if err != nil || status != http.StatusOK || json.Unmarshal(data, &result) != nil || result.Code != 200 {
		return policyContent{}, false
	}
	c := result.Content
	if kind == chatGuidelines {
		return c, c.Channel == cid && c.Rule != nil
	}
	if c.Words == nil {
		return c, false
	}
	for _, v := range c.Words {
		if v.ID <= 0 || v.ID > 1<<53-1 || !validWord(v.wordValue) {
			return c, false
		}
	}
	return c, true
}

// 요청한 항목만 스튜디오로 전달한다. 빈 목록은 전체 삭제로 해석하지 않는다.
func (e policyEdit) payload(method, kind string, id int64, live policyContent) (any, int) {
	if kind == chatGuidelines {
		if e.Rule == nil || e.Previous == nil || len(utf16.Encode([]rune(*e.Rule))) > 500 {
			return nil, 400
		}
		if normalizePolicyRule(*live.Rule) != normalizePolicyRule(*e.Previous) {
			return nil, 409
		}
		return map[string]string{"rule": *e.Rule}, 0
	}
	known := make(map[int64]bool, len(live.Words))
	for _, w := range live.Words {
		known[w.ID] = true
	}
	if id != 0 && !known[id] {
		return nil, 409
	}
	if method == http.MethodDelete {
		if id != 0 {
			return nil, 0
		}
		if len(e.IDs) == 0 || len(e.IDs) > 1000 {
			return nil, 400
		}
		for _, n := range e.IDs {
			if !known[n] {
				return nil, 409
			}
			delete(known, n)
		}
		return map[string][]int64{"prohibitWordNoList": e.IDs}, 0
	}
	if !validWord(e.wordValue) {
		return nil, 400
	}
	if method == http.MethodPost && len(live.Words) >= 1000 {
		return nil, 409
	}
	for _, w := range live.Words {
		if w.ID != id && w.wordValue == e.wordValue {
			return nil, 409
		}
	}
	return e.wordValue, 0
}

var policyWriteMu sync.Mutex
var policyWriteSequence uint64

type policyUpdate struct {
	Channel  string          `json:"channelId"`
	Kind     string          `json:"kind"`
	Revision uint64          `json:"revision"`
	OK       bool            `json:"ok"`
	Code     int             `json:"code,omitempty"`
	Message  string          `json:"message,omitempty"`
	State    json.RawMessage `json:"state,omitempty"`
}

func normalizePolicyRule(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

func policyStateJSON(kind string, state policyContent) json.RawMessage {
	var value any = state.Words
	if kind == chatGuidelines {
		value = map[string]string{"rule": normalizePolicyRule(*state.Rule)}
	}
	data, _ := json.Marshal(value)
	return data
}

func (e policyEdit) reflected(method, kind string, id int64, state policyContent) bool {
	if kind == chatGuidelines {
		return e.Rule != nil && state.Rule != nil && normalizePolicyRule(*e.Rule) == normalizePolicyRule(*state.Rule)
	}
	if method == http.MethodDelete {
		removed := make(map[int64]bool, len(e.IDs)+1)
		if id != 0 {
			removed[id] = true
		} else {
			for _, n := range e.IDs {
				removed[n] = true
			}
		}
		for _, row := range state.Words {
			if removed[row.ID] {
				return false
			}
		}
		return true
	}
	for _, row := range state.Words {
		if (id == 0 || row.ID == id) && row.wordValue == e.wordValue {
			return true
		}
	}
	return false
}

func capturePolicySession(w http.ResponseWriter, r *http.Request) (string, core.PartyRequest, func() bool) {
	dockAccountMu.RLock()
	defer dockAccountMu.RUnlock()
	if dockLoginPending() {
		respondChannelSessionChanged(w)
		return "", nil, nil
	}
	cid, request, current := captureActiveChannelSession(w, r)
	if request == nil {
		return "", nil, nil
	}
	return cid, request, func() bool { return !dockLoginPending() && current() }
}

func handleChatPolicy(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var id int64
		if raw := r.PathValue("id"); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n <= 0 {
				respondErr(w, http.StatusBadRequest, "금칙어 번호를 확인해 주세요.")
				return
			}
			id = n
		}
		write := r.Method != http.MethodGet && r.Method != http.MethodHead
		if write && r.Header.Get("X-ChzzkDock-Channel") == "" {
			respondErr(w, http.StatusBadRequest, "채널 확인이 필요합니다.")
			return
		}
		cid, request, current := capturePolicySession(w, r)
		if request == nil {
			return
		}
		var edit policyEdit
		if write {
			if (r.Method != http.MethodDelete || id == 0) && !bindJSON(w, r, &edit) {
				return
			}
			policyWriteMu.Lock()
			defer policyWriteMu.Unlock()
		}
		serveChatPolicy(w, r, kind, cid, id, edit, write, request, current)
	}
}

func serveChatPolicy(w http.ResponseWriter, r *http.Request, kind, cid string, id int64, edit policyEdit, write bool, request core.PartyRequest, current func() bool) {
	path := "/manage/v1/channels/" + cid + "/" + kind
	if !requireCurrentChannelSession(w, current) {
		return
	}
	before, readOK := readPolicy(r, request, path, kind, cid)
	if !requireCurrentChannelSession(w, current) {
		return
	}
	if !readOK {
		respondErr(w, http.StatusBadGateway, "채팅 정책 조회 실패")
		return
	}
	if !write {
		respondOK(w, policyStateJSON(kind, before))
		return
	}

	update := policyUpdate{Channel: cid, Kind: kind, Revision: policyWriteSequence}
	payload, code := edit.payload(r.Method, kind, id, before)
	if code != 0 {
		update.Code, update.Message = code, "최신 상태와 입력값을 확인해 주세요."
		update.State = policyStateJSON(kind, before)
		sendJSON(w, update, code)
		return
	}
	mutationPath := path
	if id != 0 {
		mutationPath += "/" + strconv.FormatInt(id, 10)
	}
	var body io.Reader
	contentType := ""
	if payload != nil {
		data, _ := json.Marshal(payload)
		body = bytes.NewReader(data)
		contentType = "application/json"
	}
	if !requireCurrentChannelSession(w, current) {
		return
	}
	status, data, err := request(r.Context(), r.Method, mutationPath, body, contentType)
	if !requireCurrentChannelSession(w, current) {
		return
	}
	var result struct {
		Code int `json:"code"`
	}
	acknowledged := err == nil && status == http.StatusOK && json.Unmarshal(data, &result) == nil && result.Code == 200

	// Even when the write response is uncertain, perform a single read to show
	// what the server currently has. Never repeat the mutation automatically.
	after, readOK := readPolicy(r, request, path, kind, cid)
	if !requireCurrentChannelSession(w, current) {
		return
	}
	if !readOK {
		respondErr(w, http.StatusBadGateway, "반영 여부를 확인하지 못했습니다. 새로고침으로 다시 확인해 주세요.")
		return
	}
	update.State = policyStateJSON(kind, after)
	update.OK = acknowledged && edit.reflected(r.Method, kind, id, after)
	if !update.OK {
		update.Code, update.Message = http.StatusBadGateway, "반영이 확인되지 않았습니다. 최신 상태를 확인해 주세요."
	}
	dockAccountMu.RLock()
	if !current() {
		dockAccountMu.RUnlock()
		respondChannelSessionChanged(w)
		return
	}
	policyWriteSequence++
	update.Revision = policyWriteSequence
	event, _ := json.Marshal(update)
	sendDockEvent(dockEvent{name: "chat-policy", data: string(event), current: current})
	dockAccountMu.RUnlock()
	if update.OK {
		respondOK(w, update)
		return
	}
	sendJSON(w, update, update.Code)
}
