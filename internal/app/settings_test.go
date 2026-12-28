package app

import (
	"bytes"
	"chzzk-dock/internal/core"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRestartDropsUpdateSession(t *testing.T) {
	args := []string{"--chzzk-update-confirm=once", "--chzzk-update-version=1.2.3", "--port", "8081", "--silent", "-p", "8082", "--keep"}
	if got := strings.Join(restartArgs(args), " "); got != "--silent --keep" {
		t.Fatalf("restart args: %q", got)
	}
}

func putTestSettings(s *Server, body string) int {
	w := httptest.NewRecorder()
	s.handleAppSettingsPut(w, httptest.NewRequest("POST", "/app-settings", strings.NewReader(body)))
	return w.Code
}

func TestChatHintsMergeAcrossDocks(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := newTestServer(t)
	for _, body := range []string{
		`{"dismissed_chat_hints":{"mode":true}}`,
		`{"dismissed_chat_hints":{"rules":true,"mode":false,"other":true,"words":"true"}}`,
	} {
		if got := putTestSettings(s, body); got != http.StatusOK {
			t.Fatalf("save hints: %d", got)
		}
	}
	seen := core.LoadSettings().DismissedChatHints
	if len(seen) != 2 || !seen["mode"] || !seen["rules"] {
		t.Fatalf("unexpected hints: %v", seen)
	}
}

func TestSettingsWatchdogValidationAndCommitOrder(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := newTestServer(t)
	original := core.GetWatchdogTimeoutSec()
	t.Cleanup(func() { core.SetWatchdogTimeoutSec(original) })
	for _, sec := range []int{-1, 0, 5, 60, 86400} {
		if got := putTestSettings(s, fmt.Sprintf(`{"watchdog_timeout_sec":%d}`, sec)); got != 200 {
			t.Fatalf("valid %d: %d", sec, got)
		}
		st := core.LoadSettings()
		if st.WatchdogTimeoutSec != sec || st.WatchdogDisabled != (sec == -1) || core.GetWatchdogTimeoutSec() != sec {
			t.Fatalf("disk/runtime mismatch %d", sec)
		}
	}
	path := filepath.Join(os.Getenv("LOCALAPPDATA"), "ChzzkObsDock", "settings.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"1", "-2", "4", "5.5", "86401", `"60"`, "null"} {
		if got := putTestSettings(s, `{"watchdog_timeout_sec":`+invalid+`,"theme_mode":"light"}`); got != 400 {
			t.Fatalf("invalid %s: %d", invalid, got)
		}
	}
	if err := os.Remove(path + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	if got := putTestSettings(s, `{"watchdog_timeout_sec":0,"theme_mode":"light"}`); got != 500 {
		t.Fatalf("write failure: %d", got)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || core.GetWatchdogTimeoutSec() != 86400 || core.LoadSettings().GetThemeMode() == "light" {
		t.Fatalf("published state on failure: %v", err)
	}
}

func TestSettingsFreshDiskAndNoMalformedOverwrite(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := newTestServer(t)
	if err := core.SaveConfiguredPort(8011); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(os.Getenv("LOCALAPPDATA"), "ChzzkObsDock", "settings.json")
	if err := os.WriteFile(path, []byte(`{"http_port":8012,"obs_scripts_dir":"keep","theme_mode":"dark"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := putTestSettings(s, `{"font_scale":1.5,"obs_scripts_dir":"incorrect","http_port":7000}`); got != 200 {
		t.Fatal(got)
	}
	st := core.LoadSettings()
	if st.HttpPort != 8012 || st.ObsScriptsDir != "keep" || st.FontScale != 1.5 {
		t.Fatalf("unrelated persisted value lost: %+v", st)
	}
	if got := s.setDeckTheme("dark", "light"); got != "" {
		t.Fatal(got)
	}
	if got := s.setDeckTheme("dark", "light"); got != "state_changed" {
		t.Fatal(got)
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := core.SaveConfiguredPort(8123); err == nil {
		t.Fatal("overwrote damaged file")
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "broken" || core.LoadSettings().HttpPort != 8012 {
		t.Fatal("failed write changed state", err)
	}
}

func TestSettingsConcurrentProcesses(t *testing.T) {
	if os.Getenv("CHZZK_SETTINGS_TEST_CHILD") == "1" {
		_ = core.LoadSettings() // deliberately warm an old read cache
		signal := filepath.Join(os.Getenv("LOCALAPPDATA"), "child-ready")
		if err := os.WriteFile(signal, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := core.SaveCategoryFavorites([]core.CategoryFavorite{{CategoryID: "child"}}); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := core.SaveConfiguredPort(8400); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestSettingsConcurrentProcesses$", "-test.count=1")
	cmd.Env = append(os.Environ(), "CHZZK_SETTINGS_TEST_CHILD=1")
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	var childStarted bool
	_, err := core.UpdateSettings(func(s *core.AppSettings) error {
		if err := cmd.Start(); err != nil {
			return err
		}
		childStarted = true
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(os.Getenv("LOCALAPPDATA"), "child-ready")); err == nil {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("child did not start")
			}
			time.Sleep(5 * time.Millisecond)
		}
		s.ObsScriptsDir = "parent"
		return nil
	})
	if childStarted {
		if e := cmd.Wait(); e != nil {
			t.Fatalf("child: %v %s", e, output.String())
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	// Refresh via another independent patch; both previous writers must survive.
	if err := core.SaveConfiguredPort(8401); err != nil {
		t.Fatal(err)
	}
	st := core.LoadSettings()
	if st.ObsScriptsDir != "parent" || len(st.CategoryFavorites) != 1 || st.CategoryFavorites[0].CategoryID != "child" || st.HttpPort != 8401 {
		t.Fatalf("lost concurrent patch: %+v", st)
	}
}

func TestStartupNotificationSetting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	s := newTestServer(t)
	get := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		s.handleAppSettingsGet(w, httptest.NewRequest(http.MethodGet, "/app-settings", nil))
		var data map[string]any
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatalf("settings read: %d %s", w.Code, w.Body.String())
		}
		return data
	}
	initial := get()
	if initial["notify_on_startup"] != true {
		t.Fatal("older settings must keep the startup notification on")
	}
	for _, enabled := range []bool{false, true, false} {
		body, _ := json.Marshal(map[string]bool{"notify_on_startup": enabled})
		w := httptest.NewRecorder()
		s.handleAppSettingsPut(w, httptest.NewRequest(http.MethodPut, "/app-settings", bytes.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("save failed: %s", w.Body.String())
		}
		got := get()
		if got["notify_on_startup"] != enabled || got["notify_on_shutdown"] != true || got["popup_on_start"] != initial["popup_on_start"] {
			t.Fatalf("controls not independent: %+v", got)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "ChzzkObsDock", "settings.json"))
		var persisted map[string]any
		if err != nil || json.Unmarshal(raw, &persisted) != nil || persisted["notify_on_startup"] != enabled {
			t.Fatalf("notify_on_startup not persisted: %s %v", raw, err)
		}
		if gotMessage := startupNotificationMessage(8081, false, enabled); (gotMessage != "") != enabled {
			t.Fatal("normal startup must follow the toggle")
		}
		if !strings.Contains(startupNotificationMessage(8082, true, enabled), "http://localhost:8082") {
			t.Fatal("fallback warning with actual port must remain visible")
		}
	}
}

func TestUpdateChannelSettingsAPI(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	s := newTestServer(t)
	get := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		s.handleAppSettingsGet(w, httptest.NewRequest(http.MethodGet, "/app-settings", nil))
		var value struct {
			Channel string `json:"update_channel"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &value); w.Code != http.StatusOK || err != nil {
			t.Fatalf("GET %d: %s (%v)", w.Code, w.Body.String(), err)
		}
		return value.Channel
	}
	if got := get(); got != "stable" {
		t.Fatalf("default = %q", got)
	}
	for _, tc := range []struct {
		body string
		code int
		want string
	}{
		{`{"enable_beta_updates":true}`, 200, "preview"},
		{`{"update_channel":"rc","enable_beta_updates":true}`, 200, "rc"},
		{`{"update_channel":"alpha"}`, 400, "rc"},
		{`{"update_channel":true}`, 400, "rc"},
		{`{"update_channel":"stable"}`, 200, "stable"},
	} {
		if got := putTestSettings(s, tc.body); got != tc.code {
			t.Fatalf("PUT %s: %d", tc.body, got)
		}
		if got := get(); got != tc.want {
			t.Fatalf("after %s, channel=%q, want %q", tc.body, got, tc.want)
		}
	}
}
