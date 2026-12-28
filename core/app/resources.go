package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
)

// loadResources loads embedded UI assets and default version metadata onto s.
func (s *Server) loadResources(resources fs.FS) {
	read := func(path string) []byte {
		data, err := fs.ReadFile(resources, path)
		if err != nil {
			panic(err)
		}
		return data
	}
	s.embeddedUI = resources
	s.embeddedHTML = read("ui/main-dock/index.html")
	s.embeddedOverlayManager = read("ui/overlay-settings/manager.html")
	s.embeddedStatsHTML = read("ui/stats-dock/index.html")
	s.embeddedMiniHTML = read("ui/mini-dock/index.html")
	s.embeddedAppIcon = read("packaging/icon.ico")
	s.embeddedAppIconPNG = read("docs/icon.png")
	s.appVersion, s.appVersionLoadErr = parseAppVersionFromJSON(read("packaging/versioninfo.json"))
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
