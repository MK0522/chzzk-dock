package app

import (
	"chzzk-dock/internal/core"
	"chzzk-dock/internal/party"
	"encoding/json"
	"net/http"
	"time"
)

type feverSetting struct {
	Threshold     int `json:"threshold"`
	CooltimeHours int `json:"cooltimeHours"`
}

func (v feverSetting) valid() bool {
	return v.Threshold >= 2 && v.Threshold <= 25 && v.CooltimeHours >= 1 && v.CooltimeHours <= 8
}

type feverSection struct {
	Status          string `json:"status"`
	Remaining       *int64 `json:"remainingDurationMilli,omitempty"`
	ActivationUsers *int   `json:"activationUserCount,omitempty"`
	Threshold       *int   `json:"threshold,omitempty"`
	NextLevel       *int   `json:"nextLevel,omitempty"`
	Cheese          *int64 `json:"collectedCheeseAmount,omitempty"`
	Subscriptions   *int   `json:"collectedSubscriptionAmount,omitempty"`
	Best            *int   `json:"channelBestLevel,omitempty"`
}

type feverSectionSnapshot struct {
	account remoteHistoryAccount
	at      time.Time
	value   feverSection
}

func (s *Server) invalidateFeverSection(account remoteHistoryAccount) {
	s.feverSectionMu.Lock()
	defer s.feverSectionMu.Unlock()
	if s.feverSectionCache.account == account {
		s.feverSectionCache = feverSectionSnapshot{}
	}
}

func (v feverSectionSnapshot) display(now time.Time) feverSection {
	out := v.value
	if out.Remaining != nil {
		left := max(int64(0), *out.Remaining-now.Sub(v.at).Milliseconds())
		out.Remaining = &left
	}
	return out
}

type feverAlert struct {
	Activation *bool `json:"activationAlertActive"`
	Level      *bool `json:"levelAchievedAlertActive"`
	Best       *bool `json:"bestLevelAlertActive"`
	Volume     *int  `json:"alertVolume"`
}

func (s *Server) captureFeverSession(w http.ResponseWriter, r *http.Request) (string, party.PartyRequest, func() bool) {
	s.dockAccountMu.RLock()
	defer s.dockAccountMu.RUnlock()
	cid, request, current := s.captureDisplayedChannel(w, r)
	if request == nil {
		return "", nil, nil
	}
	return cid, request, func() bool { return !s.dockLoginPending() && current() }
}
func feverRead(w http.ResponseWriter, r *http.Request, request party.PartyRequest, current func() bool, path string, dst any) bool {
	if !requireCurrentChannelSession(w, current) {
		return false
	}
	status, data, err := request(r.Context(), http.MethodGet, path, nil, "")
	if !requireCurrentChannelSession(w, current) {
		return false
	}
	if status == 401 || status == 403 {
		respondErr(w, status, "피버타임 이용 권한을 확인해 주세요.")
		return false
	}
	content, ok := core.ManagementContent(data)
	if err != nil || status != 200 || !ok || len(content) == 0 || string(content) == "null" || json.Unmarshal(content, dst) != nil {
		respondErr(w, 502, "피버타임 정보를 확인하지 못했어요.")
		return false
	}
	return true
}

func feverWrite(w http.ResponseWriter, r *http.Request, request party.PartyRequest, current func() bool, path string, body any) bool {
	if !requireCurrentChannelSession(w, current) {
		return false
	}
	data, _ := json.Marshal(body)
	status, reply, err := core.RequestManagementJSON(r.Context(), request, r.Method, path, data)
	if !requireCurrentChannelSession(w, current) {
		return false
	}
	if status == 401 || status == 403 {
		respondErr(w, status, "피버타임 이용 권한을 확인해 주세요.")
		return false
	}
	if err != nil || !core.ManagementActionOK(status, reply) {
		respondErr(w, 502, "피버타임 설정을 저장하지 못했어요.")
		return false
	}
	return true
}

func (s *Server) handleFeverSetting(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.captureFeverSession(w, r)
	if request == nil {
		return
	}
	path := core.ManagementPath(cid, "/fevertime/setting")
	var value feverSetting
	if r.Method == http.MethodPut {
		if !bindJSON(w, r, &value) {
			return
		}
		if !value.valid() {
			respondErr(w, 400, "발동 인원은 2~25명, 대기 시간은 1~8시간으로 입력해 주세요.")
			return
		}
		if !feverWrite(w, r, request, current, path, value) {
			return
		}
		respondOK(w, value)
		return
	}
	if !feverRead(w, r, request, current, path, &value) {
		return
	}
	if !value.valid() {
		respondErr(w, 502, "피버타임 설정을 확인하지 못했어요.")
		return
	}
	respondOK(w, value)
}

func (s *Server) handleFeverSection(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.captureFeverSession(w, r)
	if request == nil {
		return
	}
	_, generation := s.dockAccountSnapshot()
	account := remoteHistoryAccount{cid, generation}
	s.feverSectionMu.Lock()
	defer s.feverSectionMu.Unlock()
	if !requireCurrentChannelSession(w, current) {
		return
	}
	now := time.Now()
	cached := s.feverSectionCache
	maxAge := 60 * time.Second
	if r.URL.Query().Get("refresh") == "1" {
		maxAge = time.Second
	}
	if cached.account == account && now.Sub(cached.at) < maxAge && now.Sub(cached.at) >= 0 {
		value := cached.display(now)
		if value.Remaining == nil || *value.Remaining > 0 || cached.value.Status == "IDLE" || now.Sub(cached.at) < time.Second {
			respondOK(w, value)
			return
		}
	}
	var value feverSection
	if !feverRead(w, r, request, current, core.ManagementPath(cid, "/fevertime/section"), &value) {
		return
	}
	switch value.Status {
	case "IDLE", "COLLECTING", "RUNNING", "IN_COOLTIME":
	default:
		respondErr(w, 502, "피버타임 진행 상태를 확인하지 못했어요.")
		return
	}
	s.feverSectionCache = feverSectionSnapshot{account: account, at: time.Now(), value: value}
	respondOK(w, value)
}

func validFeverPatch(body map[string]json.RawMessage) bool {
	if len(body) != 1 {
		return false
	}
	var value *int
	return json.Unmarshal(body["alertVolume"], &value) == nil && value != nil && *value >= 0 && *value <= 100
}
func (s *Server) handleFeverAlert(w http.ResponseWriter, r *http.Request) {
	cid, request, current := s.captureFeverSession(w, r)
	if request == nil {
		return
	}
	path := core.ManagementPath(cid, "/donations/fevertime-alert-setting")
	if r.Method == http.MethodPatch {
		var edit map[string]json.RawMessage
		if !bindJSON(w, r, &edit) {
			return
		}
		if !validFeverPatch(edit) {
			respondErr(w, 400, "피버타임 알림 설정을 확인해 주세요.")
			return
		}
		if !feverWrite(w, r, request, current, path, edit) {
			return
		}
		_, generation := s.dockAccountSnapshot()
		data, _ := json.Marshal(edit)
		emitRemoteFeed(s.sendDockEvent, remoteFeedWire{Channel: cid, Kind: "fever-alert", Generation: generation, Local: true, Item: data}, current)
		respondOK(w, edit)
		return
	}
	var value feverAlert
	if !feverRead(w, r, request, current, path, &value) {
		return
	}
	if value.Activation == nil || value.Level == nil || value.Best == nil || value.Volume == nil || *value.Volume < 0 || *value.Volume > 100 {
		respondErr(w, 502, "피버타임 알림 설정을 확인하지 못했어요.")
		return
	}
	respondOK(w, value)
}
