package updater

import (
	"chzzk-dock/internal/core"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestForcedEmptyReleaseClearsOffer(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v2.0.0","draft":true}`)
	}))
	defer server.Close()
	api, cached, channel, last := GithubReleasesAPI, cachedUpdate, cachedChannel, lastCheckTime
	defer func() {
		GithubReleasesAPI, cachedUpdate, cachedChannel, lastCheckTime = api, cached, channel, last
	}()
	GithubReleasesAPI = server.URL
	cachedUpdate = &UpdateInfo{CurrentVersion: "1.0.0", LatestVersion: "v2.0.0", HasUpdate: true}
	cachedChannel, lastCheckTime = core.UpdateChannelStable, time.Now()
	for _, force := range []bool{true, false} {
		if got, err := lookupUpdate("1.0.0", core.UpdateChannelStable, force); err != nil || got.HasUpdate {
			t.Fatalf("force=%v: withdrawn release returned: %+v %v", force, got, err)
		}
	}
}

func TestUpdateChannelAllows(t *testing.T) {
	cases := []struct {
		tag                 string
		prerelease          bool
		stable, rc, preview bool
	}{
		{"v0.8.5", false, true, true, true},
		{"v0.8.5-rc1", true, false, true, true},
		{"v0.8.5-beta1", true, false, false, true},
		{"v0.8.5-alpha1", true, false, false, true},
		{"v0.8.5", true, false, false, false},
		{"v0.8.5-rc1", false, false, false, false},
		{"v0.8.5-beta1", false, false, false, false},
		{"v0.8.5-alpha1", false, false, false, false},
		{"v0.8.5-nightly1", true, false, false, false},
		{"v0.8.5-beta1-extra", true, false, false, false},
		{"v0.8", false, false, false, false},
		{"main", false, false, false, false},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s/prerelease=%t", c.tag, c.prerelease), func(t *testing.T) {
			for _, want := range []struct {
				channel core.UpdateChannel
				allows  bool
			}{
				{core.UpdateChannelStable, c.stable},
				{core.UpdateChannelRC, c.rc},
				{core.UpdateChannelPreview, c.preview},
			} {
				if got := want.channel.Allows(c.tag, c.prerelease); got != want.allows {
					t.Errorf("%q.Allows(%q, %t) = %t, want %t", want.channel, c.tag, c.prerelease, got, want.allows)
				}
			}
		})
	}
}

func TestUpdateChannelSettingsMigration(t *testing.T) {
	cases := []struct {
		name, settings string
		want           core.UpdateChannel
	}{
		{"default", `{}`, core.UpdateChannelStable},
		{"legacy disabled", `{"enable_beta_updates":false}`, core.UpdateChannelStable},
		{"legacy enabled", `{"enable_beta_updates":true}`, core.UpdateChannelPreview},
		{"explicit stable overrides legacy", `{"update_channel":"stable","enable_beta_updates":true}`, core.UpdateChannelStable},
		{"explicit RC overrides legacy", `{"update_channel":"rc","enable_beta_updates":false}`, core.UpdateChannelRC},
		{"explicit preview", `{"update_channel":"preview"}`, core.UpdateChannelPreview},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var settings core.AppSettings
			if err := json.Unmarshal([]byte(c.settings), &settings); err != nil {
				t.Fatal(err)
			}
			if got := settings.GetUpdateChannel(); got != c.want {
				t.Errorf("GetUpdateChannel() = %q, want %q", got, c.want)
			}
			for _, want := range []core.UpdateChannel{core.UpdateChannelStable, core.UpdateChannelRC, core.UpdateChannelPreview} {
				settings.SetUpdateChannel(want)
				b, err := json.Marshal(settings)
				if err != nil {
					t.Fatal(err)
				}
				var reopened core.AppSettings
				if err := json.Unmarshal(b, &reopened); err != nil {
					t.Fatal(err)
				}
				if got := reopened.GetUpdateChannel(); got != want {
					t.Errorf("round-tripped channel = %q, want %q", got, want)
				}
			}
		})
	}
}

func TestFetchUpdateReleaseUsesChannelAndPaginates(t *testing.T) {
	for _, test := range []struct {
		channel core.UpdateChannel
		want    string
	}{
		{core.UpdateChannelRC, "v0.8.5-rc2"},
		{core.UpdateChannelPreview, "v0.8.6-beta1"},
	} {
		t.Run(string(test.channel), func(t *testing.T) {
			var requests []string
			var requestsMu sync.Mutex
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestsMu.Lock()
				requests = append(requests, r.URL.Path+"?page="+r.URL.Query().Get("page"))
				requestsMu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path != "/releases" {
					http.NotFound(w, r)
					return
				}
				switch r.URL.Query().Get("page") {
				case "", "1":
					w.Header().Set("Link", fmt.Sprintf("<http://%s/releases?page=2>; rel=\"next\"", r.Host))
					fmt.Fprint(w, `[{"tag_name":"v0.9.0","prerelease":true},{"tag_name":"v0.9.0-rc1","prerelease":false},{"tag_name":"v0.9.0-beta1","prerelease":true,"draft":true}]`)
				case "2":
					fmt.Fprint(w, `[{"tag_name":"v0.8.6-beta1","prerelease":true},{"tag_name":"v0.8.5-rc2","prerelease":true},{"tag_name":"v0.8.5-rc1","prerelease":true},{"tag_name":"v0.8.4","prerelease":false}]`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			got, err := fetchUpdateRelease(context.Background(), server.Client(), server.URL+"/releases/latest", test.channel)
			if err != nil {
				t.Fatal(err)
			}
			if got.TagName != test.want {
				t.Errorf("release tag = %q, want %q", got.TagName, test.want)
			}
			requestsMu.Lock()
			defer requestsMu.Unlock()
			if len(requests) == 2 && requests[0] == "/releases?page=1" {
				requests[0] = "/releases?page="
			}
			if want := []string{"/releases?page=", "/releases?page=2"}; !reflect.DeepEqual(requests, want) {
				t.Errorf("requests = %q, want %q", requests, want)
			}
		})
	}
}
