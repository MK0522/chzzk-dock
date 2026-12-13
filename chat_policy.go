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
		if strings.ReplaceAll(strings.ReplaceAll(*live.Rule, "\r\n", "\n"), "\r", "\n") != *e.Previous {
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

func handleChatPolicy(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var id int64
		if raw := r.PathValue("id"); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n <= 0 {
				respondErr(w, 400, "금칙어 번호를 확인해 주세요.")
				return
			}
			id = n
		}
		var edit policyEdit
		write := r.Method != http.MethodGet && r.Method != http.MethodHead
		if write {
			if r.Header.Get("X-ChzzkDock-Channel") == "" {
				respondErr(w, 400, "채널 확인이 필요합니다.")
				return
			}
			if (r.Method != http.MethodDelete || id == 0) && !bindJSON(w, r, &edit) {
				return
			}
			policyWriteMu.Lock()
			defer policyWriteMu.Unlock()
		}
		cid, ok := requireDonationChannel(w, r)
		if !ok {
			return
		}
		request, current := partySession(cid)
		path := "/manage/v1/channels/" + cid + "/" + kind
		live, ok := readPolicy(r, request, path, kind, cid)
		if !current() {
			respondErr(w, 409, "계정이 변경되었습니다.")
			return
		}
		if !ok {
			respondErr(w, 502, "채팅 설정 조회 실패")
			return
		}
		if !write {
			w.Header().Set("Cache-Control", "no-store")
			if kind == chatGuidelines {
				respondOK(w, map[string]string{"rule": *live.Rule})
			} else {
				respondOK(w, live.Words)
			}
			return
		}
		payload, code := edit.payload(r.Method, kind, id, live)
		if code != 0 {
			respondErr(w, code, "최신 설정과 입력값을 확인해 주세요.")
			return
		}
		if id != 0 {
			path += "/" + strconv.FormatInt(id, 10)
		}
		var body io.Reader
		contentType := ""
		if payload != nil {
			data, _ := json.Marshal(payload)
			body = bytes.NewReader(data)
			contentType = "application/json"
		}
		if !current() {
			respondErr(w, 409, "계정이 변경되었습니다.")
			return
		}
		status, data, err := request(r.Context(), r.Method, path, body, contentType)
		var result struct {
			Code int `json:"code"`
		}
		if !current() {
			respondErr(w, 409, "계정이 변경되었습니다.")
			return
		}
		if err != nil || status != 200 || json.Unmarshal(data, &result) != nil || result.Code != 200 {
			respondErr(w, 502, "채팅 설정 변경 실패")
			return
		}
		// SSE에는 채널과 갱신 대상만 보내고 각 독이 자기 세션으로 다시 읽는다.
		event, _ := json.Marshal(map[string]string{"channelId": cid, "kind": kind})
		broadcastDockEvent("chat-policy", string(event))
		respondOK(w, map[string]bool{"ok": true})
	}
}
