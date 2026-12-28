package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"chzzk-dock/internal/core"
)

type updateRelease struct {
	TagName    string       `json:"tag_name"`
	Name       string       `json:"name"`
	Body       string       `json:"body"`
	HTMLURL    string       `json:"html_url"`
	Prerelease bool         `json:"prerelease"`
	Draft      bool         `json:"draft"`
	Assets     []setupAsset `json:"assets"`
}

func fetchUpdateRelease(ctx context.Context, client *http.Client, latestURL string, channel core.UpdateChannel) (updateRelease, error) {
	fetch := func(endpoint string, target any) (bool, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return false, err
		}
		req.Header.Set("User-Agent", "CHZZK-OBS-Dock-Updater")
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, err := client.Do(req)
		if err != nil {
			return false, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false, fmt.Errorf("GitHub API 응답 오류 (HTTP %d)", resp.StatusCode)
		}
		return strings.Contains(resp.Header.Get("Link"), `rel="next"`), json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(target)
	}
	var best updateRelease
	if channel == core.UpdateChannelStable {
		if _, err := fetch(latestURL, &best); err != nil {
			return updateRelease{}, err
		}
		if best.Draft || !channel.Allows(best.TagName, best.Prerelease) {
			return updateRelease{}, nil
		}
		return best, nil
	}
	endpoint, err := url.Parse(latestURL)
	if err != nil {
		return best, err
	}
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/latest")
	endpoint.RawPath = ""
	query := endpoint.Query()
	query.Set("per_page", "100")
	for page := 1; ; page++ {
		query.Set("page", strconv.Itoa(page))
		endpoint.RawQuery = query.Encode()
		var results []updateRelease
		next, err := fetch(endpoint.String(), &results)
		if err != nil {
			return updateRelease{}, err
		}
		for _, release := range results {
			if release.Draft || !channel.Allows(release.TagName, release.Prerelease) {
				continue
			}
			if best.TagName == "" || CompareSemVer(release.TagName, best.TagName) > 0 {
				best = release
			}
		}
		if !next || len(results) == 0 {
			return best, nil
		}
	}
}
