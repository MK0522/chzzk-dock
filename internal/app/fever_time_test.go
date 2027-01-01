package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestFeverTimeRoutes(t *testing.T) {
	const channel = "fixture_channel_123456789012345"
	const prefix = "/manage/v1/channels/" + channel
	var calls []string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls = append(calls, r.Method+" "+r.URL.Path+" "+string(b))
		switch r.Method + " " + r.URL.Path {
		case "GET " + prefix + "/fevertime/setting":
			io.WriteString(w, `{"code":200,"content":{"threshold":10,"cooltimeHours":1,"private":"hidden"}}`)
		case "PUT " + prefix + "/fevertime/setting", "PATCH " + prefix + "/donations/fevertime-alert-setting":
			io.WriteString(w, `{"code":200}`)
		case "GET " + prefix + "/fevertime/section":
			io.WriteString(w, `{"code":200,"content":{"status":"RUNNING","remainingDurationMilli":90000,"nextLevel":2,"collectedCheeseAmount":1000}}`)
		case "GET " + prefix + "/donations/fevertime-alert-setting":
			io.WriteString(w, `{"code":200,"content":{"activationAlertActive":true,"levelAchievedAlertActive":false,"bestLevelAlertActive":true,"alertVolume":90}}`)
		default:
			t.Errorf("unexpected upstream path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer mock.Close()
	s := newTestServer(t, func(cfg *ServerConfig) { cfg.ChzzkAPIBaseURL = mock.URL; cfg.HTTPClient = mock.Client() })
	setupIsolatedConfig(t, s, channel)
	run := func(method, path, body, expected string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/chzzkdock/fever-time/"+path, strings.NewReader(body))
		r.Header.Set("X-ChzzkDock-Channel", expected)
		w := httptest.NewRecorder()
		switch path {
		case "setting":
			s.handleFeverSetting(w, r)
		case "section":
			s.handleFeverSection(w, r)
		case "alert":
			s.handleFeverAlert(w, r)
		}
		if w.Code != status {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	if result := run("GET", "setting", "", channel, 200); strings.Contains(result, "chatMinCurrencyPayAmount") || strings.Contains(result, "private") {
		t.Fatal("setting payload mismatch")
	}
	run("PUT", "setting", `{"threshold":25,"cooltimeHours":8}`, channel, 200)
	run("PUT", "setting", `{"threshold":26,"cooltimeHours":1}`, channel, 400)
	run("PUT", "setting", `{"threshold":10,"cooltimeHours":0}`, channel, 400)
	run("PUT", "setting", `{"threshold":10,"cooltimeHours":1}`, "wrong", 409)
	run("PUT", "setting", `{"threshold":10,"cooltimeHours":1}`, "", 409)
	if result := run("GET", "section", "", channel, 200); !strings.Contains(result, `"status":"RUNNING"`) {
		t.Fatal("state missing")
	}
	run("GET", "section", "", channel, 200)
	run("GET", "alert", "", channel, 200)
	run("PATCH", "alert", `{"alertVolume":45}`, channel, 200)
	run("PATCH", "alert", `{"alertVolume":-1}`, channel, 400)
	run("PATCH", "alert", `{"alertVolume":10,"activationAlertActive":true}`, channel, 400)
	run("PATCH", "alert", `{"activationAlertActive":null}`, channel, 400)
	run("PATCH", "alert", `{"secret":"unsafe"}`, channel, 400)
	want := []string{"GET " + prefix + "/fevertime/setting ", "PUT " + prefix + `/fevertime/setting {"threshold":25,"cooltimeHours":8}`, "GET " + prefix + "/fevertime/section ", "GET " + prefix + "/donations/fevertime-alert-setting ", "PATCH " + prefix + `/donations/fevertime-alert-setting {"alertVolume":45}`}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("request count/shape mismatch: %v", calls)
	}
	_, generation := s.dockAccountSnapshot()
	s.invalidateFeverSection(remoteHistoryAccount{channel, generation})
	run("GET", "section", "", channel, 200)
	if len(calls) != len(want)+1 {
		t.Fatal("fever event must invalidate the shared state")
	}
}

func TestFeverSourceAndAlertPatch(t *testing.T) {
	info, err := decodeStreamingInfo([]byte(`{"content":{"fevertimeSessionIOChannelId":"synthetic-identifier"}}`))
	if err != nil || info.FeverTimeUrl != "https://chzzk.naver.com/fever-time/synthetic-identifier" {
		t.Fatal("fever source mismatch")
	}
	for _, body := range []string{`{"alertVolume":null}`, `{"alertVolume":101}`, `{"levelAchievedAlertSoundUrl":"http://example.invalid/a"}`, `{"bestLevelAlertActive":"true"}`} {
		var v map[string]json.RawMessage
		json.Unmarshal([]byte(body), &v)
		if validFeverPatch(v) {
			t.Fatalf("invalid patch accepted")
		}
	}
}
