package obs

import (
	"chzzk-dock/internal/core"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/sys/windows"
)

const legacyOBSLauncher = "chzzk_dock_launcher.lua"

// OBSLegacyRegistrations reads saved script registrations only for the selected OBS.
func OBSLegacyRegistrations(root string, portable bool) []string {
	if portable {
		return legacyOBSCollections(filepath.Join(root, "config"))
	}
	roaming, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, 0)
	if err != nil {
		return nil
	}
	return legacyOBSCollections(legacyOBSSceneRoot(roaming))
}

func legacyOBSSceneRoot(defaultRoot string) string {
	// OBSApp.cpp applies [Locations] SceneCollections for non-portable OBS.
	data := readOBSLegacyFile(filepath.Join(defaultRoot, "obs-studio", "global.ini"), 256<<10)
	section, custom := "", ""
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\uFEFF"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		if section != "Locations" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(key) == "SceneCollections" {
			custom = strings.TrimSpace(val)
		}
	}
	if custom == "" {
		return defaultRoot
	}
	custom = filepath.Clean(filepath.FromSlash(custom))
	if !core.LocalWindowsPath(custom) {
		return ""
	}
	if st, err := os.Stat(custom); err == nil && st.IsDir() {
		return custom
	} else if !os.IsNotExist(err) {
		return ""
	}
	return defaultRoot
}

func readOBSLegacyFile(path string, limit int64) []byte {
	if !core.LocalWindowsPath(path) {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > limit {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil
	}
	return data
}

func legacyOBSCollections(configRoot string) []string {
	if configRoot == "" {
		return nil
	}
	dir := filepath.Join(configRoot, "obs-studio", "basic", "scenes")
	if !core.LocalWindowsPath(dir) {
		return nil
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	seenScripts := map[string]bool{}
	seenCollections := map[string]bool{}
	var matches []string
	budget := int64(96 << 20)
	for _, f := range files {
		if len(matches) >= 24 || budget <= 0 {
			break
		}
		if f.IsDir() || !strings.EqualFold(filepath.Ext(f.Name()), ".json") {
			continue
		}
		raw := readOBSLegacyFile(filepath.Join(dir, f.Name()), min(budget, 16<<20))
		budget -= int64(len(raw))
		var scene struct {
			Name    string `json:"name"`
			Scripts []struct {
				Path string `json:"path"`
			} `json:"scripts-tool"`
		}
		if json.Unmarshal(bytes.TrimPrefix(raw, []byte("\uFEFF")), &scene) != nil {
			continue
		}
		for _, s := range scene.Scripts {
			path := filepath.FromSlash(s.Path)
			if !strings.EqualFold(filepath.Base(path), legacyOBSLauncher) || !core.LocalWindowsPath(path) {
				continue
			}
			key := strings.ToLower(path)
			owned, known := seenScripts[key]
			if !known {
				code := readOBSLegacyFile(path, 256<<10)
				owned = bytes.Contains(code, []byte("CHZZK OBS Dock Launcher (OBS Studio Lua Script)")) &&
					bytes.Contains(code, []byte("local BAKED_EXE_PATH")) && bytes.Contains(code, []byte("--obs-launch")) &&
					bytes.Contains(code, []byte("chzzk-dock.exe"))
				seenScripts[key] = owned
			}
			if !owned {
				continue
			}
			name := strings.TrimSpace(strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return -1
				}
				return r
			}, scene.Name))
			if name == "" {
				name = strings.TrimSuffix(f.Name(), filepath.Ext(f.Name()))
			}
			if !seenCollections[name] {
				seenCollections[name] = true
				matches = append(matches, name)
			}
			break
		}
	}
	return matches
}
