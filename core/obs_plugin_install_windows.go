package core

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	obsplugin "chzzk-dock/obs-plugin"
	"golang.org/x/sys/windows"
)

const (
	OBSPluginInstallFlag = "--install-obs-plugin"
	OBSPluginUpgradeFlag = "--upgrade-obs-plugin"
	obsModuleName        = "chzzk-dock.dll"
	obsPathUnavailable   = "OBS 연결 폴더를 확인할 수 없어요."
	obsFileConflict      = "OBS 플러그인 경로에 다른 파일이 있어 덮어쓰지 않았어요."
)

var ErrOBSApprovalCancelled = errors.New("관리자 승인을 취소했어요.")

// Accept only exact earlier builds that this app installed.
var previousOBSModules = map[uint32][]string{
	54272:  {"933c2fb6709d18c513e2c6890f01712e6349a21183df8f778a992e5dc2d89d52"},
	73728:  {"dc588da25cdb24cbcc1d66edf146164c9f205b3e45ad6efc0665fa226d63b0e8"},
	175616: {"ac9cb1acd4ca0424cdad4ab04365bf09d502e49a890aa8f2bc215944873b8604"},
	181760: {
		"1b11a9d131dbd9c190e44972abeb5e9adb9207df3089b7d361f96b4ed028959f",
		"7a17ae72f6dc0af7b86aa2a6600d5e149b13a5b7e4c188c5dd7678c91ccc7eb4",
	},
	216064: {"5e5acb942e0f58ee08776c95a93ff0b2479021d9dc52943d5c6abb71127df41f"},
	224256: {"1624b3b721046255fc4f0f62b5f9fe56099b6c15e1f4cdbf1938e49eb34e679b"},
	237568: {"8744805f6c50e3c4c41a9467fb72b8477c496cf8414ebc30a960677462692f8c"},
	242688: {"91b1f56beb85adb82cee2da94fe18a2c62ba351e2edd762214c054088f25e826"},
	249344: {"d18defdc38782c9fe913238329c1472ef95dff77794319979555945e9f53e903"},
	250368: {"c67d9c156f95854a5088493246ab5cd759169f308e28022b61075eade1f6b3ee"},
}

func elevatedOBSInstaller() (bool, error) {
	var value [4]byte
	var n uint32
	err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevation, &value[0], 4, &n)
	if err != nil {
		return false, err
	}
	if n != 4 {
		return false, errors.New("Windows 권한 정보를 확인하지 못했습니다.")
	}
	return value != [4]byte{}, nil
}

func defaultOBSRoot() string {
	p, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return ""
	}
	return filepath.Join(p, "obs-studio")
}

func protectedOBSACL(sd *windows.SECURITY_DESCRIPTOR, volumeRoot bool) bool {
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !privilegedOwner(owner) {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount == 0 {
		return false
	}
	const mutableRights = windows.GENERIC_ALL | windows.GENERIC_WRITE | windows.WRITE_DAC | windows.WRITE_OWNER |
		windows.DELETE | windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES | 0x40 // DELETE_CHILD
	writable := windows.ACCESS_MASK(mutableRights)
	if volumeRoot {
		// The volume may allow creation of new root directories but not altering existing children.
		writable &^= windows.FILE_APPEND_DATA
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil || ace == nil {
			return false
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		switch ace.Header.AceType {
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			if ace.Mask&writable != 0 && !privilegedOwner((*windows.SID)(unsafe.Pointer(&ace.SidStart))) {
				return false
			}
		case windows.ACCESS_DENIED_ACE_TYPE:
		default:
			return false
		}
	}
	return true
}

func privilegedOwner(sid *windows.SID) bool {
	const trustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	return sid.IsValid() && (sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) || sid.String() == trustedInstaller)
}

func protectedOBSChain(path string) bool {
	if !localOBSPath(path) {
		return false
	}
	for {
		parent := filepath.Dir(path)
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil || !protectedOBSACL(sd, parent == path) {
			return false
		}
		if parent == path {
			return true
		}
		path = parent
	}
}

type obsModuleState int

const (
	obsModuleConflict obsModuleState = iota
	obsModuleMissing
	obsModuleCurrent
	obsModulePrevious
	obsModuleCompatible
)

// This verified earlier build uses the same launcher file and readiness protocol.
const compatibleOBSModuleSize = 256000
const compatibleOBSModuleSHA = "25627f65c281beea4e908f95579f422e89a8199e9334f5917bbc57fe6bb24c01"

func (m obsModuleState) canUpgrade() bool {
	return m == obsModulePrevious || m == obsModuleCompatible
}

func obsModuleAt(path string) obsModuleState {
	h, err := windows.CreateFile(windowsPath(path), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if os.IsNotExist(err) {
		return obsModuleMissing
	}
	if err != nil {
		return obsModuleConflict
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	return identifyOBSModule(f)
}

func identifyOBSModule(f *os.File) obsModuleState {
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) != nil || info.NumberOfLinks != 1 ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 ||
		info.FileSizeHigh != 0 || (int(info.FileSizeLow) != len(obsplugin.DLL) && info.FileSizeLow != compatibleOBSModuleSize && len(previousOBSModules[info.FileSizeLow]) == 0) || info.FileSizeLow == 0 {
		return obsModuleConflict
	}
	b := make([]byte, info.FileSizeLow)
	if _, err := io.ReadFull(f, b); err != nil {
		return obsModuleConflict
	}
	if bytes.Equal(b, obsplugin.DLL) {
		return obsModuleCurrent
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(b))
	if info.FileSizeLow == compatibleOBSModuleSize && digest == compatibleOBSModuleSHA {
		return obsModuleCompatible
	}
	if len(obsplugin.DLL) != 0 && info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY == 0 && slices.Contains(previousOBSModules[info.FileSizeLow], digest) {
		return obsModulePrevious
	}
	return obsModuleConflict
}

// Pin the installer image during UAC or the destination directory during publication.
func lockOBSPath(target string, directory bool) (string, func(), error) {
	var handles []windows.Handle
	closeAll := func() {
		for _, h := range handles {
			windows.CloseHandle(h)
		}
	}
	if !localOBSPath(target) {
		return "", closeAll, errors.New("invalid installer path")
	}
	var canonical string
	for path := target; ; path = filepath.Dir(path) {
		share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE)
		flags := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS | windows.FILE_FLAG_OPEN_REPARSE_POINT)
		if path == target && !directory {
			share = windows.FILE_SHARE_READ
		}
		h, err := windows.CreateFile(windowsPath(path), windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, flags, 0)
		if err != nil {
			closeAll()
			return "", func() {}, err
		}
		handles = append(handles, h)
		var info windows.ByHandleFileInformation
		if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			closeAll()
			return "", func() {}, errors.New("reparse path")
		}
		if path == target {
			if (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
				closeAll()
				return "", func() {}, errors.New("installer path type changed")
			}
			var buf [32768]uint16
			count, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
			if err != nil || count == 0 || count >= uint32(len(buf)) {
				closeAll()
				return "", func() {}, errors.New("cannot resolve installer file")
			}
			canonical = strings.TrimPrefix(windows.UTF16ToString(buf[:count]), `\\?\`)
			if !strings.EqualFold(canonical, target) {
				closeAll()
				return "", func() {}, errors.New("installer path changed")
			}
		}
		if path == filepath.Dir(path) {
			break
		}
	}
	return canonical, closeAll, nil
}

// OBS 33 also loads legacy third-party DLLs relative to the default application.
func standardOBSInstall(root string) (path string, module obsModuleState, warning string) {
	if root == "" || !strings.EqualFold(root, defaultOBSRoot()) {
		return "", obsModuleConflict, obsPathUnavailable
	}
	dir := filepath.Join(root, "obs-plugins", "64bit")
	path = filepath.Join(dir, obsModuleName)
	if !dirExists(dir) || !protectedOBSChain(dir) || !localOBSPath(path) {
		return path, obsModuleConflict, obsPathUnavailable
	}
	module = obsModuleAt(path)
	if module == obsModuleConflict || (module != obsModuleMissing && !protectedOBSChain(path)) {
		return path, obsModuleConflict, obsFileConflict
	}
	return path, module, ""
}

// RunOBSPluginInstaller must execute before settings, windows, and the HTTP server.
func RunOBSPluginInstaller(upgrade bool) int {
	if elevated, err := elevatedOBSInstaller(); err != nil || !elevated || len(obsplugin.DLL) == 0 {
		return 11
	}
	// This mode never needs to search beside the executable for DLLs.
	kernel := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetDefaultDllDirectories")
	if kernel.Find() != nil {
		return 11
	}
	if ok, _, _ := kernel.Call(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); ok == 0 {
		return 11
	}
	root := defaultOBSRoot()
	path, module, warning := standardOBSInstall(root)
	exe := canonicalOBSExe(filepath.Join(root, "bin", "64bit", "obs64.exe"))
	if warning != "" || exe == "" || !protectedOBSChain(exe) || !trustedOBSHost(exe) {
		return 12
	}
	if IsProcessRunning("obs64.exe") || IsProcessRunning("obs32.exe") {
		return 13
	}
	if module == obsModuleCurrent {
		return 0
	}
	if upgrade != module.canUpgrade() {
		return 12
	}
	sd, err := windows.SecurityDescriptorFromString("O:BAG:SYD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FRFX;;;BU)")
	if err != nil || sd == nil {
		return 14
	}
	if err := writeOBSModule(path, sd, upgrade); err != nil {
		if errors.Is(err, errOBSRestore) {
			return 15
		}
		return 14
	}
	return 0
}

var errOBSRestore = errors.New("이전 백업(.chzzk-*.bak)이 남아 있어요. OBS를 열기 전에 연결 폴더와 상태를 확인해 주세요.")

func protectedOBSHandle(h windows.Handle) bool {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	return err == nil && protectedOBSACL(sd, false)
}

func writeOBSModule(path string, sd *windows.SECURITY_DESCRIPTOR, upgrade bool) error {
	if len(obsplugin.DLL) == 0 || filepath.Base(path) != obsModuleName || !localOBSPath(path) {
		return errors.New(obsPathUnavailable)
	}
	dir := filepath.Dir(path)
	_, unlock, err := lockOBSPath(dir, true)
	if err != nil {
		return err
	}
	defer unlock()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	base := filepath.Join(dir, fmt.Sprintf(".chzzk-%x", nonce))
	name := base + ".tmp"
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	h, err := windows.CreateFile(windowsPath(name), windows.GENERIC_WRITE|windows.READ_CONTROL|windows.DELETE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	stage := os.NewFile(uintptr(h), name)
	defer stage.Close()
	if sd != nil && !protectedOBSHandle(h) {
		err = errors.New("staged file ACL is not protected")
	} else if _, err = stage.Write(obsplugin.DLL); err == nil {
		err = stage.Sync()
	}
	if err != nil {
		_ = discardOBSFile(h)
		return err
	}
	return publishOBSModule(h, path, base+".bak", sd != nil, upgrade)
}

// Only the verified, exclusively held old file may be moved. Never replace a name
// another process acquired during staging, publication or rollback.
func publishOBSModule(stage windows.Handle, path, backup string, protected, upgrade bool) error {
	published := false
	defer func() {
		if !published {
			_ = discardOBSFile(stage)
		}
	}()
	if !upgrade {
		err := renameOBSModule(stage, path)
		published = err == nil
		return err
	}
	h, err := windows.CreateFile(windowsPath(path), windows.GENERIC_READ|windows.DELETE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	old := os.NewFile(uintptr(h), path)
	defer old.Close()
	if (protected && !protectedOBSHandle(h)) || !identifyOBSModule(old).canUpgrade() {
		return errors.New(obsFileConflict)
	}
	if err := renameOBSModule(h, backup); err != nil {
		return err
	}
	if err := renameOBSModule(stage, path); err != nil {
		if renameOBSModule(h, path) != nil {
			return errOBSRestore
		}
		return err
	}
	published = true
	if discardOBSFile(h) != nil {
		return errOBSRestore
	}
	return nil
}

func discardOBSFile(h windows.Handle) error {
	remove := byte(1)
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove, 1)
}

func renameOBSModule(h windows.Handle, path string) error {
	name, err := windows.UTF16FromString(path)
	if err != nil || len(name) > windows.MAX_LONG_PATH {
		return errors.New(obsPathUnavailable)
	}
	// FILE_RENAME_INFO, ReplaceIfExists = FALSE.
	var info struct {
		Flags  uint32
		Root   windows.Handle
		Length uint32
		Name   [windows.MAX_LONG_PATH]uint16
	}
	info.Length = uint32((len(name) - 1) * 2)
	copy(info.Name[:], name)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
}

func installStandardOBS(executable string, upgrade bool) error {
	flag := OBSPluginInstallFlag
	if upgrade {
		flag = OBSPluginUpgradeFlag
	}
	locked, closePaths, err := lockOBSPath(executable, false)
	if err != nil {
		return errors.New("앱 경로를 확인할 수 없어요. 치지직 독을 로컬 폴더에서 다시 실행해 주세요.")
	}
	defer closePaths()
	cwd, err := windows.GetSystemDirectory()
	if err != nil {
		return errors.New("Windows에서 앱 경로를 확인할 수 없어요.")
	}
	type shellExecuteInfo struct {
		Size, Mask            uint32
		Hwnd                  windows.Handle
		Verb, File, Args, Cwd *uint16
		Show                  int32
		Instance              windows.Handle
		IDList                uintptr
		Class                 *uint16
		TypeKey               windows.Handle
		Hotkey                uint32
		Icon, Process         windows.Handle
	}
	info := shellExecuteInfo{Mask: 0x40 | 0x100, Verb: windowsPath("runas"), File: windowsPath(locked), Args: windowsPath(flag), Cwd: windowsPath(cwd), Show: 1}
	info.Size = uint32(unsafe.Sizeof(info))
	method := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	if method.Find() != nil {
		return errors.New("Windows 관리자 권한 요청을 시작할 수 없습니다.")
	}
	ok, _, err := method.Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return ErrOBSApprovalCancelled
		}
		return errors.New("Windows 관리자 권한 요청을 시작할 수 없습니다.")
	}
	if info.Process == 0 {
		return errors.New("연결 상태를 확인할 수 없어요. 설정을 다시 열어 주세요.")
	}
	defer windows.CloseHandle(info.Process)
	ev, err := windows.WaitForSingleObject(info.Process, 150_000)
	if err != nil || ev != windows.WAIT_OBJECT_0 {
		return errors.New("연결 시간이 초과됐어요. 설정을 다시 열어 확인해 주세요.")
	}
	var code uint32
	if err = windows.GetExitCodeProcess(info.Process, &code); err != nil {
		return errors.New("연결 상태를 확인할 수 없어요.")
	}
	switch code {
	case 0:
		return nil
	case 11:
		return errors.New("관리자 권한으로 연결할 수 없어요.")
	case 12:
		return errors.New(obsPathUnavailable + " 기존 파일은 변경하지 않았습니다.")
	case 13:
		return errors.New("OBS를 닫고 다시 연결해 주세요.")
	case 15:
		return errOBSRestore
	default:
		return fmt.Errorf("설정에서 연결 상태를 다시 확인해 주세요. (OBS-INSTALL-%d)", code)
	}
}
