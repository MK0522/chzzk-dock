package app

import (
	"encoding/json"
	"net/http"
)

// UI state stays in memory and is shared through the existing dock event stream.
func (s *Server) handleDockUI(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.dockUIState.Lock()
		defer s.dockUIState.Unlock()
		if s.dockUIState.Latest == nil {
			respondOK(w, nil)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(s.dockUIState.Latest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256*1024)
	var message struct {
		Source  string          `json:"source"`
		State   json.RawMessage `json:"state,omitempty"`
		Confirm *int            `json:"confirm,omitempty"`
		Owner   string          `json:"owner,omitempty"`
		Scroll  *struct {
			Channel string  `json:"channel"`
			ID      string  `json:"id"`
			Ratio   float64 `json:"ratio"`
		} `json:"scroll,omitempty"`
		Sequence uint64 `json:"sequence"`
	}
	if !bindJSON(w, r, &message) {
		return
	}
	if message.Source == "" || len(message.Source) > 128 || (len(message.State) == 0 && message.Confirm == nil && message.Scroll == nil) {
		respondErr(w, http.StatusBadRequest, "화면 상태를 확인해 주세요.")
		return
	}
	if sc := message.Scroll; sc != nil && (sc.ID == "" || len(sc.ID) > 128 || len(sc.Channel) > 64 || sc.Ratio < 0 || sc.Ratio > 1) {
		respondErr(w, http.StatusBadRequest, "스크롤 위치를 확인해 주세요.")
		return
	}
	s.dockUIState.Lock()
	defer s.dockUIState.Unlock()
	s.dockUIState.Sequence++
	message.Sequence = s.dockUIState.Sequence
	data, err := json.Marshal(message)
	if err != nil {
		respondErr(w, http.StatusBadRequest, "화면 상태를 확인해 주세요.")
		return
	}
	if len(message.State) > 0 {
		s.dockUIState.Latest = data
	}
	s.broadcastDockEvent("dock-ui", string(data))
	respondOK(w, map[string]any{"ok": true})
}
