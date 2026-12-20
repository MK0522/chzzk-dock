package app

import (
	"bytes"
	"chzzk-dock/core"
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

func putTestSettings(body string) int {
	w := httptest.NewRecorder()
	handleAppSettingsPut(w, httptest.NewRequest("POST", "/app-settings", strings.NewReader(body)))
	return w.Code
}

func TestSettingsWatchdogValidationAndCommitOrder(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	original := core.GetWatchdogTimeoutSec()
	t.Cleanup(func() { core.SetWatchdogTimeoutSec(original) })
	for _, sec := range []int{-1, 0, 5, 60, 86400} {
		if got := putTestSettings(fmt.Sprintf(`{"watchdog_timeout_sec":%d}`, sec)); got != 200 {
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
		if got := putTestSettings(`{"watchdog_timeout_sec":` + invalid + `,"theme_mode":"light"}`); got != 400 {
			t.Fatalf("invalid %s: %d", invalid, got)
		}
	}
	if err := os.Remove(path + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	if got := putTestSettings(`{"watchdog_timeout_sec":0,"theme_mode":"light"}`); got != 500 {
		t.Fatalf("write failure: %d", got)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || core.GetWatchdogTimeoutSec() != 86400 || core.LoadSettings().GetThemeMode() == "light" {
		t.Fatalf("published state on failure: %v", err)
	}
}

func TestSettingsFreshDiskAndNoMalformedOverwrite(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := core.SaveConfiguredPort(8011); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(os.Getenv("LOCALAPPDATA"), "ChzzkObsDock", "settings.json")
	if err := os.WriteFile(path, []byte(`{"http_port":8012,"obs_scripts_dir":"keep","theme_mode":"dark"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := putTestSettings(`{"font_scale":1.5,"obs_scripts_dir":"incorrect","http_port":7000}`); got != 200 {
		t.Fatal(got)
	}
	st := core.LoadSettings()
	if st.HttpPort != 8012 || st.ObsScriptsDir != "keep" || st.FontScale != 1.5 {
		t.Fatalf("unrelated persisted value lost: %+v", st)
	}
	if got := setDeckTheme("dark", "light"); got != "" {
		t.Fatal(got)
	}
	if got := setDeckTheme("dark", "light"); got != "state_changed" {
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
	get := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		handleAppSettingsGet(w, httptest.NewRequest(http.MethodGet, "/app-settings", nil))
		var data map[string]any
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatalf("settings read: %d %s", w.Code, w.Body.String())
		}
		return data
	}
	if get()["notify_on_startup"] != true {
		t.Fatal("older settings must keep the startup notification on")
	}
	for _, enabled := range []bool{false, true, false} {
		body, _ := json.Marshal(map[string]bool{"notify_on_startup": enabled})
		w := httptest.NewRecorder()
		handleAppSettingsPut(w, httptest.NewRequest(http.MethodPut, "/app-settings", bytes.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("save failed: %s", w.Body.String())
		}
		got := get()
		if got["notify_on_startup"] != enabled || got["notify_on_shutdown"] != true || got["popup_on_start"] != false {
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
