package obs

import (
	"chzzk-dock/internal/core"
	"bytes"
	"crypto/rand"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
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
var ErrOBSRunning = errors.New("OBS를 닫고 다시 연결해 주세요.")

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
	if !core.LocalWindowsPath(path) {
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

const (
	maxOBSModuleSize    = 4 << 20
	obsProductName      = "CHZZK OBS Dock"
	obsInternalFileName = "chzzk-dock.dll"
)

func (m obsModuleState) canUpgrade() bool {
	return m == obsModulePrevious || m == obsModuleCompatible
}

func obsModuleAt(path string) obsModuleState {
	h, err := windows.CreateFile(core.WindowsExtendedPath(path), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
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
	maxSize := uint32(maxOBSModuleSize)
	if uint32(len(obsplugin.DLL)) > maxSize {
		maxSize = uint32(len(obsplugin.DLL))
	}
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info) != nil || info.NumberOfLinks != 1 ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 ||
		info.FileSizeHigh != 0 || info.FileSizeLow == 0 || info.FileSizeLow > maxSize {
		return obsModuleConflict
	}
	b := make([]byte, info.FileSizeLow)
	if _, err := io.ReadFull(f, b); err != nil {
		return obsModuleConflict
	}
	installed, ok := obsModuleProductVersion(b)
	if !ok {
		return obsModuleConflict
	}
	if len(obsplugin.DLL) == 0 {
		if installed.legacy {
			return obsModuleCompatible // Can relink this verified protocol without a payload.
		}
		return obsModuleConflict
	}
	embedded, ok := obsModuleProductVersion(obsplugin.DLL)
	if !ok {
		return obsModuleConflict
	}
	state := obsModuleStateForVersions(installed.version, embedded.version)
	if state == obsModulePrevious && installed.legacy {
		state = obsModuleCompatible
	}
	if state.canUpgrade() && info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0 {
		return obsModuleConflict
	}
	return state
}

const firstVersionedOBSModule = "0.8.3-beta2" // Released before the plugin adopted integer versions.

func obsModuleRevision(version string) (uint16, bool) {
	switch version {
	case "":
		return 0, true // Unversioned legacy installation.
	case firstVersionedOBSModule:
		return 1, true // Same native plugin as revision 1.
	}
	// Windows stores the revision in a 16-bit fixed file-version field.
	n, err := strconv.ParseUint(version, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != version {
		return 0, false
	}
	return uint16(n), true
}

func obsModuleStateForVersions(installed, embedded string) obsModuleState {
	have, recognized := obsModuleRevision(installed)
	want, valid := obsModuleRevision(embedded)
	if !recognized || !valid || want == 0 {
		return obsModuleConflict
	}
	if have < want {
		return obsModulePrevious
	}
	return obsModuleCurrent // Same revision or newer: never replace it.
}

type obsModuleIdentity struct {
	version string
	legacy  bool // Verified identity and readiness protocol from before version resources.
}

func obsModuleProductVersion(data []byte) (obsModuleIdentity, bool) {
	f, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return obsModuleIdentity{}, false
	}
	defer f.Close()
	if f.FileHeader.Characteristics&pe.IMAGE_FILE_DLL == 0 || f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return obsModuleIdentity{}, false
	}
	verData, ok := readPEVersionResource(f, data)
	if !ok {
		return obsModuleIdentity{}, false
	}
	if verData == nil {
		legacy := recognizedLegacyOBSModule(f, data)
		return obsModuleIdentity{legacy: legacy}, legacy
	}
	stringsMap := core.ParsePEVersionStrings(verData)
	if !strings.EqualFold(strings.TrimSpace(stringsMap["ProductName"]), obsProductName) ||
		!strings.EqualFold(strings.TrimSpace(stringsMap["InternalName"]), obsInternalFileName) {
		return obsModuleIdentity{}, false
	}
	return obsModuleIdentity{version: strings.TrimSpace(stringsMap["ProductVersion"])}, true
}

// recognizedLegacyOBSModule checks names emitted by the pre-version-resource
// MSVC builds, without loading the DLL. These identify the product, not its publisher.
func recognizedLegacyOBSModule(f *pe.File, data []byte) bool {
	opt, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || opt.NumberOfRvaAndSizes == 0 {
		return false
	}
	// The official builds put immutable strings and their export directory in .rdata.
	sec := f.Section(".rdata")
	if sec == nil || sec.Characteristics&pe.IMAGE_SCN_MEM_READ == 0 ||
		sec.Characteristics&(pe.IMAGE_SCN_MEM_WRITE|pe.IMAGE_SCN_MEM_EXECUTE) != 0 ||
		uint64(sec.Offset)+uint64(sec.Size) > uint64(len(data)) {
		return false
	}
	ro := data[sec.Offset : uint64(sec.Offset)+uint64(sec.Size)]
	at := func(rva uint32) []byte {
		if rva < sec.VirtualAddress || uint64(rva-sec.VirtualAddress) >= uint64(len(ro)) {
			return nil
		}
		return ro[rva-sec.VirtualAddress:]
	}
	export := opt.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_EXPORT]
	dir := at(export.VirtualAddress)
	if export.Size < 40 || len(dir) < 40 ||
		!bytes.HasPrefix(at(binary.LittleEndian.Uint32(dir[12:])), []byte(obsInternalFileName+"\x00")) {
		return false
	}
	// Require the named OBS export and the product description/dock IDs used in all four legacy tags.
	names := at(binary.LittleEndian.Uint32(dir[32:]))
	count := binary.LittleEndian.Uint32(dir[24:])
	if uint64(count)*4 > uint64(len(names)) {
		return false
	}
	descriptionExport := false
	for i := uint32(0); i < count; i++ {
		if bytes.HasPrefix(at(binary.LittleEndian.Uint32(names[i*4:])), []byte("obs_module_description\x00")) {
			descriptionExport = true
			break
		}
	}
	if !descriptionExport {
		return false
	}
	for _, marker := range []string{"CHZZK Dock for OBS Studio\x00", "chzzk-dock.main\x00", "chzzk-dock.mini\x00", "chzzk-dock.stats\x00", "GET /obs-plugin/ready HTTP/1.1\r\n"} {
		if !bytes.Contains(ro, []byte(marker)) {
			return false
		}
	}
	return true
}

func readPEVersionResource(f *pe.File, data []byte) ([]byte, bool) {
	sec := f.Section(".rsrc")
	if sec == nil {
		return nil, true // No version resource; a malformed resource is an error.
	}
	rsrc, err := sec.Data()
	if err != nil || len(rsrc) < 16 {
		return nil, false
	}
	// Walk 3-level Windows resource directory: type(16=RT_VERSION) -> name -> lang.
	count := int(binary.LittleEndian.Uint16(rsrc[12:14])) + int(binary.LittleEndian.Uint16(rsrc[14:16]))
	if count > (len(rsrc)-16)/8 {
		return nil, false
	}
	typeOff, ok := core.WalkPEResourceDir(rsrc, 0, 16, true)
	if !ok {
		_, malformed := core.WalkPEResourceDir(rsrc, 0, 16, false)
		return nil, !malformed // No RT_VERSION is allowed; a broken RT_VERSION is not.
	}
	nameOff, ok := core.WalkPEResourceDir(rsrc, typeOff, 0, true)
	if !ok {
		return nil, false
	}
	dataEntryOff, ok := core.WalkPEResourceDir(rsrc, nameOff, 0, false)
	if !ok || dataEntryOff+16 > len(rsrc) {
		return nil, false
	}
	rva := binary.LittleEndian.Uint32(rsrc[dataEntryOff : dataEntryOff+4])
	size := binary.LittleEndian.Uint32(rsrc[dataEntryOff+4 : dataEntryOff+8])
	if rva < sec.VirtualAddress || size == 0 {
		return nil, false
	}
	off := uint64(sec.Offset) + uint64(rva-sec.VirtualAddress)
	if off+uint64(size) > uint64(len(data)) {
		return nil, false
	}
	return data[off : off+uint64(size)], true
}


func existingOBSDir(root, dir string) (string, bool) {
	cur := dir
	for {
		info, err := os.Lstat(cur)
		if err == nil {
			return cur, info.IsDir()
		}
		if !os.IsNotExist(err) || strings.EqualFold(cur, root) {
			return "", false
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		cur = parent
	}
}

func ensureProtectedOBSDir(dir, root string, sd *windows.SECURITY_DESCRIPTOR) error {
	if !core.LocalWindowsPath(dir) || !strings.EqualFold(filepath.Dir(filepath.Dir(dir)), root) {
		return errors.New(obsPathUnavailable)
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	for _, target := range []string{filepath.Dir(dir), dir} {
		err := windows.CreateDirectory(core.WindowsExtendedPath(target), &sa)
		if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return err
		}
		if !dirExists(target) || !protectedOBSChain(target) {
			return errors.New(obsPathUnavailable)
		}
	}
	return nil
}

// OBS 33 also loads legacy third-party DLLs relative to the default application.
func standardOBSInstall(root string) (path string, module obsModuleState, warning string) {
	if root == "" || !strings.EqualFold(root, defaultOBSRoot()) {
		return "", obsModuleConflict, obsPathUnavailable
	}
	dir := filepath.Join(root, "obs-plugins", "64bit")
	path = filepath.Join(dir, obsModuleName)
	existing, isDir := existingOBSDir(root, dir)
	if !isDir || !core.LocalWindowsPath(path) || !protectedOBSChain(existing) {
		return path, obsModuleConflict, obsPathUnavailable
	}
	if existing == dir {
		module = obsModuleAt(path)
	} else {
		module = obsModuleMissing
	}
	if len(obsplugin.DLL) == 0 && module != obsModuleCompatible && module != obsModuleMissing {
		return path, obsModuleConflict, "이 빌드에는 OBS 플러그인 설치 파일이 없어요."
	}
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
	if core.IsProcessRunning("obs64.exe") || core.IsProcessRunning("obs32.exe") {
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
	if err := ensureProtectedOBSDir(filepath.Dir(path), root, sd); err != nil {
		return 12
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
	if len(obsplugin.DLL) == 0 || filepath.Base(path) != obsModuleName || !core.LocalWindowsPath(path) {
		return errors.New(obsPathUnavailable)
	}
	dir := filepath.Dir(path)
	_, unlock, err := core.LockFilePath(dir, true)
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
	h, err := windows.CreateFile(core.WindowsExtendedPath(name), windows.GENERIC_WRITE|windows.READ_CONTROL|windows.DELETE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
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
		_ = core.DiscardLockedFile(h)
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
			_ = core.DiscardLockedFile(stage)
		}
	}()
	if !upgrade {
		err := renameOBSModule(stage, path)
		published = err == nil
		return err
	}
	h, err := windows.CreateFile(core.WindowsExtendedPath(path), windows.GENERIC_READ|windows.DELETE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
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
	if core.DiscardLockedFile(h) != nil {
		return errOBSRestore
	}
	return nil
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
	locked, closePaths, err := core.LockFilePath(executable, false)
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
	info := shellExecuteInfo{Mask: 0x40 | 0x100, Verb: core.WindowsExtendedPath("runas"), File: core.WindowsExtendedPath(locked), Args: core.WindowsExtendedPath(flag), Cwd: core.WindowsExtendedPath(cwd), Show: 1}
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
		return ErrOBSRunning
	case 15:
		return errOBSRestore
	default:
		return fmt.Errorf("설정에서 연결 상태를 다시 확인해 주세요. (OBS-INSTALL-%d)", code)
	}
}
