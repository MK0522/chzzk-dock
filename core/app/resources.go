package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
)

var (
	embeddedUI             fs.FS
	embeddedHTML           []byte
	embeddedOverlayManager []byte
	embeddedStatsHTML      []byte
	embeddedMiniHTML       []byte
	embeddedAppIcon        []byte
	embeddedAppIconPNG     []byte

	APP_VERSION       string
	runtimeAppVersion string
	appVersionLoadErr error
)

// Load the same resources before starting any workers in the app or test server.
func loadResources(resources fs.FS) {
	read := func(path string) []byte {
		data, err := fs.ReadFile(resources, path)
		if err != nil {
			panic(err)
		}
		return data
	}
	embeddedUI = resources
	embeddedHTML = read("ui/main-dock/index.html")
	embeddedOverlayManager = read("ui/overlay-settings/manager.html")
	embeddedStatsHTML = read("ui/stats-dock/index.html")
	embeddedMiniHTML = read("ui/mini-dock/index.html")
	embeddedAppIcon = read("packaging/icon.ico")
	embeddedAppIconPNG = read("docs/icon.png")
	APP_VERSION, appVersionLoadErr = parseAppVersionFromJSON(read("packaging/versioninfo.json"))
	runtimeAppVersion = APP_VERSION
}

func parseAppVersionFromJSON(raw []byte) (string, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var vi struct {
		StringFileInfo struct {
			ProductVersion string `json:"ProductVersion"`
		} `json:"StringFileInfo"`
	}
	if err := json.Unmarshal(raw, &vi); err != nil {
		return "v0.0.0-dev", err
	}
	ver := strings.TrimSpace(vi.StringFileInfo.ProductVersion)
	if ver == "" {
		return "v0.0.0-dev", fmt.Errorf("ProductVersion이 비어 있음")
	}
	if !strings.HasPrefix(ver, "v") && !strings.HasPrefix(ver, "V") {
		return "v" + ver, nil
	}
	return ver, nil
}
