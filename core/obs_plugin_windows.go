package core

import (
	"crypto/sha256"
	"debug/pe"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"

	obsplugin "chzzk-dock/obs-plugin"
	"golang.org/x/sys/windows"
)

type OBSPluginRequest struct {
	Dir                      string  `json:"custom_dir"`
	CheckOnly                bool    `json:"check_only"`
	Install                  bool    `json:"install"`
	Upgrade                  bool    `json:"upgrade"`
	Portable                 bool    `json:"portable"`
	ExpectedLinkedExecutable *string `json:"expected_linked_executable"`
}

type OBSPluginStatus struct {
	UpgradeRequired  bool   `json:"upgrade_required"`
	Supported        bool   `json:"supported"`
	Installed        bool   `json:"installed"`
	Linked           bool   `json:"linked"`
	AutoStart        bool   `json:"auto_start"`
	Portable         bool   `json:"portable"`
	InstallBlocked   bool   `json:"install_blocked"`
	Warning          string `json:"warning,omitempty"`
	DLL              string `json:"dll,omitempty"`
	Executable       string `json:"executable,omitempty"`
	LinkedExecutable string `json:"linked_executable,omitempty"`
	launcher         string
}

var (
	trustDLL       = windows.NewLazySystemDLL("wintrust.dll")
	obsTrustData   = trustDLL.NewProc("WTHelperProvDataFromStateData")
	obsTrustSigner = trustDLL.NewProc("WTHelperGetProvSignerFromChain")
)

func windowsPath(path string) *uint16 {
	p, _ := windows.UTF16PtrFromString(path)
	return p
}

func canonicalOBSExe(path string) string {
	if !localOBSPath(path) || !fileExistsNonDir(path) {
		return ""
	}
	handle, err := windows.CreateFile(windowsPath(path), windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(handle)
	var result [32768]uint16
	n, err := windows.GetFinalPathNameByHandle(handle, &result[0], uint32(len(result)), 0)
	if err != nil || n == 0 || n >= uint32(len(result)) {
		return ""
	}
	native := strings.TrimPrefix(windows.UTF16ToString(result[:n]), `\\?\`)
	if !localOBSPath(native) || !strings.EqualFold(filepath.Base(native), "obs64.exe") {
		return ""
	}
	return native
}

func ResolveExistingOBSRoot(selected string) string {
	selected = strings.TrimSpace(selected)
	if !filepath.IsAbs(selected) {
		return ""
	}
	selected = filepath.Clean(selected)
	for _, root := range []string{DeriveObsRootDir(selected), filepath.Join(selected, "obs-studio")} {
		if root == "" || !localOBSPath(root) {
			continue
		}
		if canonicalOBSExe(filepath.Join(root, "bin", "64bit", "obs64.exe")) != "" ||
			(localOBSPath(filepath.Join(root, "bin", "32bit", "obs32.exe")) && fileExistsNonDir(filepath.Join(root, "bin", "32bit", "obs32.exe"))) {
			return root
		}
	}
	return ""
}

func DetectOBSRoot() (string, bool) {
	if root := ResolveExistingOBSRoot(FindRunningObsPath()); root != "" {
		return root, true
	}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86} {
		if dir, err := windows.KnownFolderPath(id, 0); err == nil {
			if root := ResolveExistingOBSRoot(filepath.Join(dir, "obs-studio")); root != "" {
				return root, true
			}
		}
	}
	return "", false
}

func trustedOBSHost(exe string) bool {
	peFile, err := pe.Open(exe)
	if err != nil {
		return false
	}
	machine := peFile.Machine
	peFile.Close()
	if machine != pe.IMAGE_FILE_MACHINE_AMD64 || getExecutableMajorVersion(exe) != 33 {
		return false
	}

	file := windows.WinTrustFileInfo{FilePath: windowsPath(exe)}
	file.Size = uint32(unsafe.Sizeof(file))
	data := windows.WinTrustData{
		UIChoice: windows.WTD_UI_NONE, RevocationChecks: windows.WTD_REVOKE_NONE,
		UnionChoice: windows.WTD_CHOICE_FILE, FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
		StateAction: windows.WTD_STATEACTION_VERIFY,
		ProvFlags:   windows.WTD_CACHE_ONLY_URL_RETRIEVAL | windows.WTD_REVOCATION_CHECK_NONE | windows.WTD_DISABLE_MD2_MD4,
	}
	data.Size = uint32(unsafe.Sizeof(data))
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	defer func() {
		data.StateAction = windows.WTD_STATEACTION_CLOSE
		_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	}()
	if err != nil || obsTrustData.Find() != nil || obsTrustSigner.Find() != nil {
		return false
	}
	provider, _, _ := obsTrustData.Call(uintptr(data.StateData))
	if provider == 0 {
		return false
	}
	type cert struct {
		Size uint32
		Cert *windows.CertContext
	}
	type signer struct {
		Size  uint32
		Time  windows.Filetime
		Count uint32
		Chain *cert
	}
	address, _, _ := obsTrustSigner.Call(provider, 0, 0, 0)
	if address == 0 {
		return false
	}
	var s signer
	if err := windows.ReadProcessMemory(windows.CurrentProcess(), address, (*byte)(unsafe.Pointer(&s)), unsafe.Sizeof(s), nil); err != nil ||
		uintptr(s.Size) < unsafe.Sizeof(s) || s.Count < 1 || s.Chain == nil ||
		uintptr(s.Chain.Size) < unsafe.Sizeof(cert{}) || s.Chain.Cert == nil {
		return false
	}
	var name [128]uint16
	n := windows.CertGetNameString(s.Chain.Cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &name[0], uint32(len(name)))
	return n > 1 && n < uint32(len(name)) && windows.UTF16ToString(name[:n]) == "OBS Project, LLC"
}

func OBSPluginFor(root string) *OBSPluginStatus {
	if root == "" {
		return nil
	}
	exe := canonicalOBSExe(filepath.Join(root, "bin", "64bit", "obs64.exe"))
	if exe == "" || !trustedOBSHost(exe) {
		return &OBSPluginStatus{Warning: "자동 연결에는 공식 OBS Studio 33(64비트)이 필요해요."}
	}
	app, err := os.Executable()
	if err != nil || len(app) > 4096 || !strings.EqualFold(filepath.Base(app), "chzzk-dock.exe") || !localOBSPath(app) || !fileExistsNonDir(app) {
		return &OBSPluginStatus{Warning: "치지직 독 실행 파일 경로를 확인할 수 없습니다."}
	}
	p := &OBSPluginStatus{Supported: true, Executable: app}
	for _, name := range []string{"portable_mode.txt", "portable_mode", "obs_portable_mode.txt", "obs_portable_mode"} {
		marker := filepath.Join(root, name)
		if localOBSPath(marker) && fileExistsNonDir(marker) {
			p.Portable = true
			break
		}
	}
	var config, launcherName string
	var module obsModuleState
	if p.Portable {
		p.DLL = filepath.Join(root, "plugins", "chzzk-dock", obsModuleName)
		config = filepath.Join(root, "config", "obs-studio")
		launcherName = "launcher.txt"
	} else {
		roaming, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, 0)
		if err != nil {
			return &OBSPluginStatus{Warning: "Windows의 OBS 연결 폴더를 확인할 수 없습니다."}
		}
		p.DLL, module, p.Warning = standardOBSInstall(root)
		p.InstallBlocked = p.Warning != ""
		config = filepath.Join(roaming, "obs-studio")
		launcherName = fmt.Sprintf("launcher-%x.txt", sha256.Sum256([]byte(exe)))
	}
	if p.InstallBlocked {
		return p
	}
	p.launcher = filepath.Join(config, "plugin_config", "chzzk-dock", launcherName)
	if !localOBSPath(p.launcher) || (p.Portable && (!localOBSPath(p.DLL) || !localOBSPath(filepath.Join(filepath.Dir(p.DLL), "data")))) {
		return &OBSPluginStatus{Warning: "이 폴더에는 연결할 수 없어요. 다른 OBS 폴더를 선택해 주세요."}
	}
	if p.Portable {
		module = obsModuleAt(p.DLL)
		if module == obsModuleConflict {
			p.InstallBlocked = true
			p.Warning = obsFileConflict
			return p
		}
	}
	if len(obsplugin.DLL) == 0 && module != obsModuleCompatible {
		return &OBSPluginStatus{Warning: "이 빌드에는 OBS 플러그인 설치 파일이 없어요."}
	}
	p.UpgradeRequired = len(obsplugin.DLL) != 0 && module.canUpgrade()
	p.Installed = module == obsModuleCurrent || module == obsModuleCompatible
	p.readLauncherState()
	return p
}

func (p *OBSPluginStatus) readLauncherState() {
	if !p.Installed && !p.UpgradeRequired {
		return
	}
	if launcher := readOBSLauncher(p.launcher); launcher != "" {
		p.Linked = strings.EqualFold(launcher, p.Executable)
		p.AutoStart = p.Linked && obsAutoStart(p.launcher)
		if !p.Linked && validOBSLauncherDisplay(launcher) {
			p.LinkedExecutable = launcher
		}
	}
}

func readOBSLauncher(path string) string {
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) > 4096 {
		return ""
	}
	return string(b)
}

func validOBSLauncherDisplay(path string) bool {
	return utf8.ValidString(path) && !strings.ContainsAny(path, "<>|?*") &&
		!strings.ContainsFunc(path, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) &&
		strings.EqualFold(filepath.Base(path), "chzzk-dock.exe") && localOBSPath(path) && filepath.IsLocal(path[3:])
}

func (p *OBSPluginStatus) matches(req OBSPluginRequest) bool {
	if p.InstallBlocked || req.Portable != p.Portable || (req.Install && req.Upgrade) {
		return false
	}
	if req.Upgrade {
		return p.UpgradeRequired
	}
	if req.Install {
		return !p.Installed && !p.UpgradeRequired
	}
	return p.Installed && (req.ExpectedLinkedExecutable == nil || strings.EqualFold(p.LinkedExecutable, *req.ExpectedLinkedExecutable))
}

func LinkOBSPlugin(req OBSPluginRequest) error {
	root := req.Dir
	if elevated, err := elevatedOBSInstaller(); err != nil || elevated {
		return errors.New("치지직 독을 관리자 권한 없이 다시 실행해 주세요.")
	}
	p := OBSPluginFor(root)
	if p == nil || !p.Supported || ResolveExistingOBSRoot(root) != root {
		return errors.New("OBS 경로가 바뀌었어요. 폴더를 다시 선택해 주세요.")
	}
	if p.InstallBlocked {
		return errors.New(p.Warning)
	}
	if !p.matches(req) {
		return errors.New("연결 상태가 바뀌었어요. 설정을 다시 열어 주세요.")
	}
	if req.Install || req.Upgrade {
		if IsProcessRunning("obs64.exe") || IsProcessRunning("obs32.exe") {
			return ErrOBSRunning
		}
		if !p.Portable {
			if err := installStandardOBS(p.Executable, req.Upgrade); err != nil {
				return err
			}
		} else {
			err := os.MkdirAll(filepath.Join(filepath.Dir(p.DLL), "data"), 0700)
			if err == nil {
				err = writeOBSModule(p.DLL, nil, req.Upgrade)
			}
			if errors.Is(err, errOBSRestore) {
				return err
			}
			if err != nil {
				return errors.New("OBS를 닫고 폴더 쓰기 권한을 확인해 주세요.")
			}
		}
		installed := OBSPluginFor(root)
		if installed == nil || !installed.Installed || installed.UpgradeRequired || installed.DLL != p.DLL || installed.launcher != p.launcher {
			return errors.New("필요한 파일을 확인할 수 없어 연결하지 않았어요.")
		}
		p = installed
	}
	return p.applyLauncher(req)
}

func (p *OBSPluginStatus) applyLauncher(req OBSPluginRequest) error {
	// A DLL-only update must neither replace an existing link nor create a missing one.
	if !req.Upgrade && !p.Linked && replaceOBSFile(p.launcher, []byte(p.Executable)) != nil {
		return errors.New("앱 경로를 저장하지 못했어요. 폴더 쓰기 권한을 확인해 주세요.")
	}
	return nil
}

// A companion marker preserves the launcher path and defaults legacy links to enabled.
func obsAutoStart(launcher string) bool {
	_, err := os.Lstat(launcher + ".no-autostart")
	return os.IsNotExist(err)
}

func SetOBSAutoStart(root string, enabled bool) error {
	p := OBSPluginFor(root)
	if p == nil || !p.Linked {
		return errors.New("OBS 연결을 먼저 확인해 주세요.")
	}
	return setOBSAutoStart(p.launcher, enabled)
}

func setOBSAutoStart(launcher string, enabled bool) error {
	marker := launcher + ".no-autostart"
	if !localOBSPath(marker) {
		return errors.New("자동 시작 설정 파일 경로를 확인할 수 없어요.")
	}
	info, err := os.Lstat(marker)
	if err == nil && !info.Mode().IsRegular() || err != nil && !os.IsNotExist(err) {
		return errors.New("자동 시작 설정 파일을 확인할 수 없어요.")
	}
	if enabled {
		if os.IsNotExist(err) {
			return nil
		}
		return os.Remove(marker)
	}
	if info != nil {
		return nil
	}
	return replaceOBSFile(marker, []byte("off\n"))
}

// Only files on local volumes, with no junctions or symlinks in the path.
func localOBSPath(path string) bool {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || filepath.Clean(path) != path || strings.ContainsAny(path[2:], ":\r\n\"") {
		return false
	}
	root, err := windows.UTF16PtrFromString(path[:3])
	if err != nil {
		return false
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
	default:
		return false
	}
	dir := path[:3]
	for _, part := range strings.Split(path[3:], "\\") {
		dir = filepath.Join(dir, part)
		p, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			return false
		}
		attrs, err := windows.GetFileAttributes(p)
		if os.IsNotExist(err) {
			return true
		}
		if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
	}
	return true
}

func replaceOBSFile(path string, data []byte) error {
	return writeFileAtomic(path, data, ".chzzk-*")
}
