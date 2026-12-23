package core

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const setupAssetName = "chzzk-dock-setup.exe"
const replaceConfirmFlag = "--chzzk-update-confirm="
const replaceVersionFlag = "--chzzk-update-version="
const uninstallRecord = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{C8B3E4D1-0A8F-4D3B-9A2E-4F8A3B1C5D7E}_is1`

var errReplaceNoShutdown = errors.New("현재 앱을 정상 종료할 수 없어 실행 파일 업데이트를 진행하지 않았어요.")
var errReplaceNotReady = errors.New("설치기가 교체 대상을 확인하지 못했어요. 현재 파일과 실행 상태를 유지합니다.")

var errUpdateLocation = errors.New("실행 파일과 등록된 설치 위치를 안전하게 확인하지 못했어요. 현재 버전을 유지합니다.")
var errReplaceUnavailable = errors.New("이 릴리스는 옮긴 EXE의 제자리 업데이트를 지원하지 않아요. 현재 파일을 유지합니다.")

type setupAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
	URL    string `json:"browser_download_url"`
}

func selectSetupAsset(assets []setupAsset) (setupAsset, bool) {
	return selectNamedUpdateAsset(assets, setupAssetName)
}

func selectNamedUpdateAsset(assets []setupAsset, name string) (setupAsset, bool) {
	var found setupAsset
	for _, a := range assets {
		if !strings.EqualFold(a.Name, name) {
			continue
		}
		if found.Name != "" || a.Name != name {
			return setupAsset{}, false
		}
		found = a
	}
	return found, found.Name != ""
}

func (a setupAsset) supportsReplacement(tag string) bool {
	return normalizeReplaceTag(tag) != "" && a.Name == setupAssetName && a.Size > 0 &&
		strings.HasPrefix(a.Digest, "sha256:") && normalizeSHA256Hex(a.Digest) != "" &&
		a.URL == updateDownloadPrefix+url.PathEscape(tag)+"/"+setupAssetName
}

type installation struct {
	root    string
	machine bool
}
type updateRoute struct {
	target   string
	replace  bool
	machine  bool
	portable bool
}
type installLookup func(registry.Key, uint32) (string, bool, error)

func readInstallation(hive registry.Key, view uint32) (string, bool, error) {
	k, e := registry.OpenKey(hive, uninstallRecord, registry.QUERY_VALUE|view)
	if errors.Is(e, registry.ErrNotExist) {
		return "", false, nil
	}
	if e != nil {
		return "", false, e
	}
	defer k.Close()
	var path string
	for _, name := range []string{"InstallLocation", "Inno Setup: App Path"} {
		v, typ, err := k.GetStringValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil || typ != registry.SZ || v == "" {
			return "", false, errUpdateLocation
		}
		v = strings.TrimRight(v, `\`)
		if !localOBSPath(v) || filepath.Dir(v) == v || (path != "" && !strings.EqualFold(path, v)) {
			return "", false, errUpdateLocation
		}
		path = v
	}
	if path == "" {
		return "", false, errUpdateLocation
	}
	return path, true, nil
}

func selectUpdateRoute(exe string, lookup installLookup, capable, elevated bool) (updateRoute, error) {
	if !localOBSPath(exe) || !strings.EqualFold(filepath.Ext(exe), ".exe") {
		return updateRoute{}, errUpdateLocation
	}
	var owner *installation
	for _, hive := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, view := range []uint32{registry.WOW64_32KEY, registry.WOW64_64KEY} {
			path, ok, e := lookup(hive, view)
			if e != nil {
				return updateRoute{}, errUpdateLocation
			}
			if !ok {
				continue
			}
			machine := hive == registry.LOCAL_MACHINE
			// Refuse conflicting scopes/views: never guess what Inno would select.
			if owner != nil && (owner.machine != machine || !strings.EqualFold(owner.root, path)) {
				return updateRoute{}, errUpdateLocation
			}
			owner = &installation{path, machine}
		}
	}
	if owner != nil && strings.EqualFold(filepath.Join(owner.root, "chzzk-dock.exe"), exe) {
		// Preserve the registered scope; only normal installation can request /ALLUSERS.
		a, e := os.Stat(exe)
		if e != nil {
			return updateRoute{}, errUpdateLocation
		}
		b, e := os.Stat(filepath.Join(owner.root, "chzzk-dock.exe"))
		if e != nil || !os.SameFile(a, b) {
			return updateRoute{}, errUpdateLocation
		}
		return updateRoute{target: exe, machine: owner.machine}, nil
	}
	if !capable {
		return updateRoute{}, errReplaceUnavailable
	}
	if elevated {
		return updateRoute{}, errors.New("옮긴 EXE는 일반 사용자 권한으로 실행한 뒤 업데이트해 주세요.")
	}
	return updateRoute{target: exe, replace: true}, nil
}

func currentUpdateRoute(capable bool) (updateRoute, error) {
	exe, e := os.Executable()
	if e != nil {
		return updateRoute{}, errUpdateLocation
	}
	// Canonical path and single-link file identity must agree before routing.
	canonical, release, e := lockOBSPath(exe, false)
	if e != nil {
		return updateRoute{}, errUpdateLocation
	}
	defer release()
	f, err := openSingleLinkEXE(canonical)
	if err != nil {
		return updateRoute{}, err
	}
	defer f.Close()
	elevated := windows.GetCurrentProcessToken().IsElevated()
	if IsPortable() {
		if elevated {
			return updateRoute{}, errors.New("포터블을 일반 사용자 권한으로 실행한 뒤 업데이트해 주세요.")
		}
		return updateRoute{target: canonical, portable: true}, nil
	}
	return selectUpdateRoute(canonical, readInstallation, capable, elevated)
}

func openSingleLinkEXE(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errUpdateLocation
	}
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &fi); err != nil || fi.NumberOfLinks != 1 {
		f.Close()
		return nil, errUpdateLocation
	}
	return f, nil
}

func normalizeReplaceTag(tag string) string {
	version := strings.TrimPrefix(tag, "v")
	if !releaseVersion.MatchString(version) {
		return ""
	}
	return version
}

func validSession(s string) bool {
	b, e := hex.DecodeString(s)
	return len(b) == 16 && e == nil && strings.ToLower(s) == s
}
func replaceArgs(r updateRoute, pid int, digest, nonce, version string) ([]string, error) {
	if !r.replace {
		scope := "/CURRENTUSER"
		if r.machine {
			scope = "/ALLUSERS"
		}
		return []string{"/SILENT", "/SP-", scope}, nil
	}
	digest = normalizeSHA256Hex(digest)
	if r.machine || !localOBSPath(r.target) || !strings.EqualFold(filepath.Ext(r.target), ".exe") ||
		pid < 1 || digest == "" || !validSession(nonce) || !releaseVersion.MatchString(version) {
		return nil, errUpdateLocation
	}
	return []string{
		"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/SP-", "/CURRENTUSER",
		"/CHZZKREPLACE=1", "/CHZZKTARGET=" + r.target, "/CHZZKOLDPID=" + strconv.Itoa(pid),
		"/CHZZKOLDSHA256=" + digest, "/CHZZKSESSION=" + nonce, "/CHZZKNEWVERSION=" + version,
	}, nil
}

// Wait for the verified installer to pin the original process and EXE before
// allowing shutdown. No user-supplied path, shell command or directory override.
func launchUpdateSetup(installer string, info UpdateInfo, chosen updateRoute, recheck func(bool) (updateRoute, error)) error {
	current, e := recheck(info.replaceCapable)
	if e != nil {
		return e
	}
	if current != chosen {
		return errUpdateLocation
	}
	locked, unlock, e := lockOBSPath(installer, false)
	if e != nil {
		return errors.New("설치 파일을 안전하게 열지 못했어요.")
	}
	defer unlock()
	if !verifyFileSHA256(locked, info.AssetDigest) {
		return errors.New("설치 파일 무결성 검증에 실패했어요.")
	}
	var ready, proceed windows.Handle
	var nonce, digest string
	if current.replace {
		if !info.replaceCapable {
			return errReplaceUnavailable
		}
		old, release, e := lockOBSPath(current.target, false)
		if e != nil {
			return errUpdateLocation
		}
		defer release()
		f, e := openSingleLinkEXE(old)
		if e != nil {
			return e
		}
		digest, e = fileSHA256(f)
		f.Close()
		if e != nil {
			return errUpdateLocation
		}
		var random [16]byte
		if _, e := rand.Read(random[:]); e != nil {
			return e
		}
		nonce = hex.EncodeToString(random[:])
		ready, e = windows.CreateEvent(nil, 1, 0, windowsPath(`Local\ChzzkReplaceReady-`+nonce))
		if ready != 0 {
			defer windows.CloseHandle(ready)
		}
		if e != nil {
			return errors.New("업데이트 확인 채널을 열지 못했어요.")
		}
		proceed, e = windows.CreateEvent(nil, 1, 0, windowsPath(`Local\ChzzkReplaceProceed-`+nonce))
		if proceed != 0 {
			defer windows.CloseHandle(proceed)
		}
		if e != nil {
			return errors.New("업데이트 승인 채널을 열지 못했어요.")
		}
	}
	args, e := replaceArgs(current, os.Getpid(), digest, nonce, normalizeReplaceTag(info.LatestVersion))
	if e != nil {
		return e
	}
	cmd := exec.Command(locked, args...)
	DetachFromJob(cmd)
	deadline := time.Now().Add(30 * time.Second)
	if e = info.withCurrentChannel(cmd.Start); e != nil {
		return fmt.Errorf("설치기를 실행하지 못했어요: %w", e)
	}
	defer cmd.Process.Release()
	if ready != 0 {
		// Never treat process exit as success. Observe early setup refusals too.
		ph, e := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
		if e != nil {
			return errors.New("설치기의 실행 상태를 확인하지 못했어요.")
		}
		defer windows.CloseHandle(ph)
		return info.authorizeReplacement(ready, ph, proceed, deadline)
	}
	return nil
}

// A parent exit alone never authorizes replacement. Late Ready cannot lead to Proceed.
func (info UpdateInfo) authorizeReplacement(ready, child, proceed windows.Handle, deadline time.Time) error {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return errReplaceNotReady
	}
	status, err := windows.WaitForMultipleObjects([]windows.Handle{ready, child}, false, uint32((remaining+time.Millisecond-1)/time.Millisecond))
	if err != nil || status != windows.WAIT_OBJECT_0 {
		return errReplaceNotReady
	}
	return info.withCurrentChannel(func() error {
		if exited, err := windows.WaitForSingleObject(child, 0); err != nil || exited != uint32(windows.WAIT_TIMEOUT) || !time.Now().Before(deadline) {
			return errReplaceNotReady
		}
		return windows.SetEvent(proceed)
	})
}

func (info UpdateInfo) withCurrentChannel(commit func() error) error {
	_, err := withLockedSettings(func(_ string, settings AppSettings) (AppSettings, error) {
		if settings.GetUpdateChannel() != info.Channel || !info.Channel.Allows(info.LatestVersion, strings.Contains(info.LatestVersion, "-")) {
			return settings, errors.New("업데이트 채널이 바뀌었습니다. 새 채널에서 다시 확인해 주세요.")
		}
		return settings, commit()
	})
	return err
}

func IsUpdateStartupArg(arg string) bool {
	return strings.HasPrefix(arg, replaceConfirmFlag) || strings.HasPrefix(arg, replaceVersionFlag)
}

// UpdateStartupHealthTimeout bounds new-app confirmation in both EXE replacement modes.
// The Inno replacement path mirrors this duration as RxStartupHealthMillis.
const UpdateStartupHealthTimeout = 30 * time.Second

// Only the restarted main process calls this, after acquiring its mutex,
// initializing UI resources and binding the HTTP listener.
func ConfirmUpdateStartup(ctx context.Context, args []string, appVersion string, check func(context.Context) bool) error {
	if len(args) == 0 || !strings.HasPrefix(args[0], replaceConfirmFlag) {
		return nil
	}
	nonce := strings.TrimPrefix(args[0], replaceConfirmFlag)
	if !validSession(nonce) || len(args) != 2 {
		return errors.New("잘못된 업데이트 확인 번호")
	}
	expected, ok := strings.CutPrefix(args[1], replaceVersionFlag)
	if !ok || !releaseVersion.MatchString(expected) || normalizeReplaceTag(appVersion) != expected {
		return errors.New("실행한 독의 버전이 요청된 업데이트 버전과 다릅니다.")
	}
	h, e := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, windowsPath(`Local\ChzzkReplaceHealthy-`+nonce))
	if e != nil {
		return e
	}
	defer windows.CloseHandle(h)
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	ctx, cancel := context.WithTimeout(ctx, UpdateStartupHealthTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	for ctx.Err() == nil {
		if check(ctx) && ctx.Err() == nil && time.Now().Before(deadline) {
			return windows.SetEvent(h)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return errors.New("새 독의 HTTP 서비스를 제한 시간 안에 확인하지 못했어요.")
}

const (
	portableUpdateAssetName       = "chzzk-dock-portable-win-x64.zip"
	updateDownloadPrefix          = "https://github.com/MK0522/chzzk-dock/releases/download/"
	portableUpdateEXEName         = "chzzk-dock.exe"
	portableUpdateFileDescription = "CHZZK OBS Dock (포터블)"
	portableUpdateMaxArchiveBytes = 128 << 20
	portableUpdateMaxEXEBytes     = 96 << 20
	portableUpdateMaxDocBytes     = 1 << 20
)

func selectPortableUpdateAsset(assets []setupAsset, tag string) (setupAsset, error) {
	asset, ok := selectNamedUpdateAsset(assets, portableUpdateAssetName)
	if !ok {
		return setupAsset{}, errors.New("이 릴리스에서 Windows 포터블 ZIP 하나를 확인할 수 없습니다.")
	}
	if !portableAssetMatchesTag(asset, tag) {
		return setupAsset{}, errors.New("릴리스의 Windows 포터블 ZIP 정보가 올바르지 않습니다.")
	}
	return asset, nil
}

func validPortablePackageSize(size int64) bool {
	return size > 0 && size <= portableUpdateMaxArchiveBytes
}

func portableAssetMatchesTag(a setupAsset, tag string) bool {
	return a.Name == portableUpdateAssetName && normalizeReplaceTag(tag) != "" &&
		validPortablePackageSize(a.Size) && strings.HasPrefix(a.Digest, "sha256:") &&
		normalizeSHA256Hex(a.Digest) != "" &&
		a.URL == updateDownloadPrefix+url.PathEscape(tag)+"/"+portableUpdateAssetName
}

func launchPortableUpdate(path string, info UpdateInfo, chosen updateRoute, recheck func(bool) (updateRoute, error)) error {
	current, err := recheck(false)
	if err != nil {
		return err
	}
	if current != chosen || !current.portable || !info.Portable {
		return errUpdateLocation
	}
	locked, unlock, err := lockOBSPath(path, false)
	if err != nil {
		return err
	}
	defer unlock()
	pkg, err := os.Open(locked)
	if err != nil {
		return err
	}
	defer pkg.Close()
	stat, err := pkg.Stat()
	if err != nil || !stat.Mode().IsRegular() || !validPortablePackageSize(stat.Size()) || stat.Size() != info.AssetSize {
		return errors.New("포터블 ZIP 크기 또는 파일 형식이 올바르지 않습니다.")
	}
	hash, err := fileSHA256(pkg)
	if err != nil || hash != info.AssetDigest {
		return errors.New("포터블 ZIP 무결성 검증에 실패했습니다.")
	}
	dir, err := createPortableUpdateDir(current.target)
	if err != nil {
		return err
	}
	stage := filepath.Join(dir, portableStageName)
	accepted := false
	defer func() {
		if !accepted {
			_ = os.Remove(stage)
			_ = os.Remove(dir)
		}
	}()
	// zip.NewReader uses ReaderAt: extract from the same pinned handle that was hashed.
	exeHash, err := stagePortableUpdateEXE(pkg, stage, info.LatestVersion)
	if err != nil {
		return err
	}
	if err := launchPortableReplacement(current.target, stage, exeHash, info); err != nil {
		return err
	}
	accepted = true
	return nil
}

// Only materialize the EXE in the private staging directory; leave Data alone.
func stagePortableUpdateEXE(pkg *os.File, stagePath, version string) (digest string, result error) {
	expected := normalizeReplaceTag(version)
	if expected == "" || !localOBSPath(stagePath) || !filepath.IsLocal(filepath.Base(stagePath)) {
		return "", errors.New("포터블 업데이트 임시 경로나 버전이 올바르지 않습니다.")
	}
	info, err := pkg.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || !validPortablePackageSize(info.Size()) {
		return "", errors.New("포터블 ZIP 크기 또는 파일 형식이 올바르지 않습니다.")
	}
	archive, err := zip.NewReader(pkg, info.Size())
	if err != nil {
		return "", fmt.Errorf("포터블 ZIP 열기: %w", err)
	}
	exe, err := portableUpdateZIPEntry(archive.File, info.Size())
	if err != nil {
		return "", err
	}

	_, unpin, err := lockOBSPath(filepath.Dir(stagePath), true)
	if err != nil {
		return "", err
	}
	defer unpin()
	output, err := os.OpenFile(stagePath, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer func() {
		result = errors.Join(result, output.Close())
		if result != nil {
			digest = ""
			result = errors.Join(result, os.Remove(stagePath))
		}
	}()
	hasher := sha256.New()
	if err = copyPortableUpdateZIPEntry(io.MultiWriter(output, hasher), exe); err != nil {
		return "", err
	}
	if err = validatePortableUpdatePE(output, int64(exe.UncompressedSize64), expected); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), output.Sync()
}

func portableUpdateZIPEntry(entries []*zip.File, archiveBytes int64) (*zip.File, error) {
	if len(entries) != 3 {
		return nil, errors.New("포터블 ZIP 구성 파일 수가 올바르지 않습니다.")
	}
	seen := make(map[string]bool, 3)
	var exe *zip.File
	for _, e := range entries {
		var limit uint64 = portableUpdateMaxDocBytes
		switch e.Name {
		case portableUpdateEXEName:
			exe = e
			limit = portableUpdateMaxEXEBytes
		case "LICENSE", "README.txt":
		default:
			return nil, errors.New("포터블 ZIP에 허용되지 않는 이름이나 경로가 있습니다.")
		}
		if seen[e.Name] || !e.Mode().IsRegular() || e.Flags&1 != 0 ||
			(e.Method != zip.Store && e.Method != zip.Deflate) ||
			e.CompressedSize64 == 0 || e.CompressedSize64 > uint64(archiveBytes) ||
			e.UncompressedSize64 == 0 || e.UncompressedSize64 > limit {
			return nil, errors.New("포터블 ZIP 항목이 중복되었거나 안전한 파일 제한을 초과합니다.")
		}
		seen[e.Name] = true
		if e.Name != portableUpdateEXEName {
			if err := copyPortableUpdateZIPEntry(io.Discard, e); err != nil {
				return nil, err
			}
		}
	}
	return exe, nil
}

func copyPortableUpdateZIPEntry(dst io.Writer, entry *zip.File) error {
	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	size := int64(entry.UncompressedSize64)
	written, err := io.Copy(dst, io.LimitReader(src, size+1))
	if err != nil {
		return err
	}
	if written != size {
		return errors.New("포터블 ZIP 항목 크기가 일치하지 않습니다.")
	}
	return nil
}

func validatePortableUpdatePE(file io.ReaderAt, fileSize int64, expected string) error {
	var sig [2]byte
	if _, err := file.ReadAt(sig[:], 0); err != nil || string(sig[:]) != "MZ" {
		return errors.New("포터블 실행 파일의 Windows 형식이 올바르지 않습니다.")
	}
	f, err := pe.NewFile(file)
	if err != nil {
		return errors.New("포터블 실행 파일의 Windows 형식이 올바르지 않습니다.")
	}
	defer f.Close()
	h, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || h.AddressOfEntryPoint == 0 || f.Machine != pe.IMAGE_FILE_MACHINE_AMD64 ||
		f.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 || f.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return errors.New("포터블 실행 파일은 Windows x64 앱이어야 합니다.")
	}
	// Read only the bounded resource section, not the full staged EXE.
	sec := f.Section(".rsrc")
	if sec == nil || sec.Size < 16 || sec.Size > 8<<20 || uint64(sec.Offset)+uint64(sec.Size) > uint64(fileSize) {
		return errors.New("포터블 실행 파일의 버전 리소스를 읽을 수 없습니다.")
	}
	resource, err := sec.Data()
	if err != nil {
		return err
	}
	typeOff, ok := walkPEResourceDir(resource, 0, 16, true)
	if !ok {
		return errors.New("포터블 실행 파일의 버전 리소스가 없습니다.")
	}
	nameOff, ok := walkPEResourceDir(resource, typeOff, 0, true)
	if !ok {
		return errors.New("포터블 실행 파일의 버전 이름이 올바르지 않습니다.")
	}
	dataOff, ok := walkPEResourceDir(resource, nameOff, 0, false)
	if !ok || dataOff+16 > len(resource) {
		return errors.New("포터블 실행 파일의 버전 항목이 올바르지 않습니다.")
	}
	rva := binary.LittleEndian.Uint32(resource[dataOff:])
	size := binary.LittleEndian.Uint32(resource[dataOff+4:])
	if rva < sec.VirtualAddress || size == 0 || size > 65535 {
		return errors.New("포터블 실행 파일의 버전 리소스 위치가 올바르지 않습니다.")
	}
	offset := uint64(rva - sec.VirtualAddress)
	if offset+uint64(size) > uint64(len(resource)) {
		return errors.New("포터블 실행 파일의 버전 리소스 크기가 올바르지 않습니다.")
	}
	meta := parsePEVersionStrings(resource[offset : offset+uint64(size)])
	if meta["ProductVersion"] != expected || meta["FileDescription"] != portableUpdateFileDescription {
		return errors.New("포터블 실행 파일의 제품 버전 또는 포터블 표시가 일치하지 않습니다.")
	}
	return nil
}

const PortableUpdateHelperFlag = "--chzzk-portable-apply"
const portableUpdatePrefix = ".chzzk-update-"
const portableStageName = "chzzk-dock.exe"
const portableHelperName = "dock-update-helper.exe"
const portableBackupName = "chzzk-dock.previous.exe"

var portableReplaceProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")
var errPortableApply = errors.New("포터블 업데이트 파일을 안전하게 바꿀 수 없어요. 현재 실행 파일을 유지합니다.")

func portableStageSession(target, staged string) string {
	dir := filepath.Dir(staged)
	if !localOBSPath(target) || !localOBSPath(staged) ||
		!strings.EqualFold(filepath.Ext(target), ".exe") ||
		filepath.Base(staged) != portableStageName ||
		!strings.EqualFold(filepath.Dir(target), filepath.Dir(dir)) {
		return ""
	}
	nonce, ok := strings.CutPrefix(filepath.Base(dir), portableUpdatePrefix)
	if !ok || !validSession(nonce) {
		return ""
	}
	return nonce
}

// createPortableUpdateDir reserves a same-volume directory for only this update.
func createPortableUpdateDir(target string) (string, error) {
	if !IsPortable() || windows.GetCurrentProcessToken().IsElevated() || !localOBSPath(target) {
		return "", errPortableApply
	}
	exe, e := os.Executable()
	if e != nil || !strings.EqualFold(exe, target) {
		return "", errPortableApply
	}
	_, unlock, e := lockOBSPath(filepath.Dir(target), true)
	if e != nil {
		return "", errPortableApply
	}
	defer unlock()
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	dir := filepath.Join(filepath.Dir(target), portableUpdatePrefix+hex.EncodeToString(random[:]))
	if err := os.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

type portableFileID struct{ volume, hi, lo uint32 }

func openPortableUpdateFile(path string) (*os.File, portableFileID, error) {
	return openPortableUpdateFileWithAccess(path, windows.GENERIC_READ)
}

func openPortableUpdateFileWithAccess(path string, access uint32) (*os.File, portableFileID, error) {
	var id portableFileID
	h, err := windows.CreateFile(windowsPath(path), access, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, id, err
	}
	id, err = portableFileIdentity(h)
	if err != nil {
		windows.CloseHandle(h)
		return nil, id, err
	}
	return os.NewFile(uintptr(h), path), id, nil
}

func portableFileIdentity(h windows.Handle) (portableFileID, error) {
	var b windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &b) != nil || b.NumberOfLinks != 1 ||
		b.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 ||
		(b.FileIndexHigh == 0 && b.FileIndexLow == 0) {
		return portableFileID{}, errPortableApply
	}
	return portableFileID{b.VolumeSerialNumber, b.FileIndexHigh, b.FileIndexLow}, nil
}

func portableFileMatches(path, digest string, id portableFileID) bool {
	f, got, e := openPortableUpdateFile(path)
	if e != nil {
		return false
	}
	defer f.Close()
	actual, e := fileSHA256(f)
	return e == nil && id == got && actual == digest
}

func windowsImageOf(h windows.Handle) (string, error) {
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

func portableProcessRunning(h windows.Handle) bool {
	status, e := windows.WaitForSingleObject(h, 0)
	return e == nil && status == uint32(windows.WAIT_TIMEOUT)
}

func portableIsSignaled(h windows.Handle, millis uint32) bool {
	status, e := windows.WaitForSingleObject(h, millis)
	return e == nil && status == windows.WAIT_OBJECT_0
}

func portableHasConsent(proceed, parent windows.Handle, millis uint32) bool {
	// If the original sets Proceed and then exits, Win32 returns the first
	// signaled object. Parent exit alone always fails this gate.
	status, e := windows.WaitForMultipleObjects([]windows.Handle{proceed, parent}, false, millis)
	return e == nil && status == windows.WAIT_OBJECT_0
}

func portableHandleArg(arg string) (windows.Handle, error) {
	n, err := strconv.ParseUint(arg, 10, strconv.IntSize)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != arg {
		return 0, errPortableApply
	}
	return windows.Handle(n), nil
}

func stageRuntimePortableHelper(source *os.File, helper string) error {
	out, err := os.OpenFile(helper, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, source)
	syncErr := out.Sync()
	closeErr := out.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		_ = os.Remove(helper)
		return err
	}
	return nil
}

// launchPortableReplacement returns only once the copied running application has
// authenticated the prepared transaction, and the currently selected channel
// explicitly approves it. The caller must then quit normally.
func launchPortableReplacement(target, staged, expectedEXESHA256 string, info UpdateInfo) error {
	expected := normalizeReplaceTag(info.LatestVersion)
	digest := normalizeSHA256Hex(expectedEXESHA256)
	nonce := portableStageSession(target, staged)
	if !IsPortable() || windows.GetCurrentProcessToken().IsElevated() || expected == "" || digest == "" || nonce == "" {
		return errPortableApply
	}
	exe, e := os.Executable()
	if e != nil || !strings.EqualFold(exe, target) {
		return errPortableApply
	}
	dir := filepath.Dir(staged)
	_, unpin, e := lockOBSPath(dir, true)
	if e != nil {
		return errPortableApply
	}
	defer unpin()
	_, untarget, e := lockOBSPath(target, false)
	if e != nil {
		return errPortableApply
	}
	defer untarget()
	original, _, e := openPortableUpdateFile(target)
	if e != nil {
		return errPortableApply
	}
	defer original.Close()
	oldDigest, e := fileSHA256(original)
	if e != nil || oldDigest == digest {
		return errPortableApply
	}
	if _, e = original.Seek(0, io.SeekStart); e != nil {
		return e
	}

	helper := filepath.Join(dir, portableHelperName)
	if e = stageRuntimePortableHelper(original, helper); e != nil {
		return e
	}
	accepted := false
	defer func() {
		if !accepted {
			_ = os.Remove(helper)
		}
	}()
	_, unhelper, e := lockOBSPath(helper, false)
	if e != nil {
		return errPortableApply
	}
	defer unhelper()
	if !verifyFileSHA256(helper, oldDigest) {
		return errPortableApply
	}

	// No consent handle is nameable or passed on to a normal app. The child
	// has only copied handles for the actual original process and these
	// per-spawn events. Numeric command-line values alone convey no authority.
	ready, e := windows.CreateEvent(nil, 1, 0, nil)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(ready)
	proceed, e := windows.CreateEvent(nil, 1, 0, nil)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(proceed)
	duplicate := func(source windows.Handle, access uint32) (windows.Handle, error) {
		var out windows.Handle
		process := windows.CurrentProcess()
		err := windows.DuplicateHandle(process, source, process, &out, access, true, 0)
		return out, err
	}
	var handles []syscall.Handle
	for i, source := range []windows.Handle{windows.CurrentProcess(), ready, proceed} {
		access := []uint32{windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE, windows.EVENT_MODIFY_STATE, windows.SYNCHRONIZE}[i]
		fd, e := duplicate(source, access)
		if e != nil {
			return e
		}
		defer windows.CloseHandle(fd)
		handles = append(handles, syscall.Handle(fd))
	}
	cmd := exec.Command(helper, PortableUpdateHelperFlag,
		strconv.FormatUint(uint64(handles[0]), 10), strconv.FormatUint(uint64(handles[1]), 10),
		strconv.FormatUint(uint64(handles[2]), 10), oldDigest, digest, expected)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: handles}
	DetachFromJob(cmd)
	deadline := time.Now().Add(30 * time.Second)
	if e := info.withCurrentChannel(cmd.Start); e != nil {
		return e
	}
	defer cmd.Process.Release()
	child, e := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if e != nil {
		return errPortableApply
	}
	defer windows.CloseHandle(child)
	if e := info.authorizeReplacement(ready, child, proceed, deadline); e != nil {
		// The helper cannot replace without consent and exits on its own
		// after a bounded wait; do not terminate processes on error.
		go cleanupPortableRuntimeHelper(dir)
		return errPortableApply
	}
	accepted = true
	return nil
}

// RunPortableUpdateHelper is dispatched before settings, Data, mutexes and UI.
// Its source app path comes from the original process handle, not CLI text.
func RunPortableUpdateHelper(args []string) int {
	if len(args) != 6 || !IsPortable() || windows.GetCurrentProcessToken().IsElevated() {
		return 1
	}
	parent, e1 := portableHandleArg(args[0])
	ready, e2 := portableHandleArg(args[1])
	proceed, e3 := portableHandleArg(args[2])
	old, new := normalizeSHA256Hex(args[3]), normalizeSHA256Hex(args[4])
	version := args[5]
	if e1 != nil || e2 != nil || e3 != nil || parent == ready || parent == proceed || ready == proceed ||
		old == "" || new == "" || old == new || !releaseVersion.MatchString(version) {
		return 1
	}
	for _, h := range []windows.Handle{parent, ready, proceed} {
		defer windows.CloseHandle(h)
		if windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, 0) != nil {
			return 1
		}
	}
	pid, err := windows.GetProcessId(parent)
	if err != nil || pid == 0 || int(pid) != os.Getppid() || !portableProcessRunning(parent) {
		return 1
	}
	target, err := windowsImageOf(parent)
	helper, selfErr := os.Executable()
	staged := filepath.Join(filepath.Dir(helper), portableStageName)
	nonce := portableStageSession(target, staged)
	if err != nil || selfErr != nil || nonce == "" ||
		filepath.Base(helper) != portableHelperName || !verifyFileSHA256(helper, old) {
		return 1
	}
	dir := filepath.Dir(helper)
	stageDir, unpin, err := lockOBSPath(dir, true)
	if err != nil {
		return 1
	}
	defer unpin()
	backup := filepath.Join(stageDir, portableBackupName)
	if _, err := os.Lstat(backup); !os.IsNotExist(err) {
		return 1
	}

	original, oldID, err := openPortableUpdateFile(target)
	if err != nil {
		return 1
	}
	defer original.Close()
	newFile, newID, err := openPortableUpdateFile(staged)
	if err != nil {
		return 1
	}
	defer newFile.Close()
	oldHash, e1 := fileSHA256(original)
	newHash, e2 := fileSHA256(newFile)
	newStat, e3 := newFile.Stat()
	if e1 != nil || e2 != nil || e3 != nil || oldHash != old || newHash != new ||
		oldID == newID || oldID.volume != newID.volume ||
		validatePortableUpdatePE(newFile, newStat.Size(), version) != nil {
		return 1
	}
	healthy, err := windows.CreateEvent(nil, 1, 0, windowsPath("Local\\ChzzkReplaceHealthy-"+nonce))
	if healthy != 0 {
		defer windows.CloseHandle(healthy)
	}
	if err != nil || !portableProcessRunning(parent) || windows.SetEvent(ready) != nil ||
		!portableHasConsent(proceed, parent, 15000) || !portableIsSignaled(parent, 30000) {
		return 1
	}

	// Keep file/ancestor identities pinned until the old process is gone.
	// Windows ReplaceFileW needs to open both files with DELETE access.
	original.Close()
	newFile.Close()
	if !portableFileMatches(target, old, oldID) || !portableFileMatches(staged, new, newID) {
		portableUpdateWarning("실행 파일이 바뀌어 업데이트를 중단했어요.")
		if portableFileMatches(target, old, oldID) {
			_ = startPortableNormal(target)
		}
		return 1
	}
	swapped := portableReplaceFile(target, staged, backup) == nil
	if !swapped || !portableFileMatches(target, new, newID) || !portableFileMatches(backup, old, oldID) {
		recoverPortableTarget(target, backup, old, new, oldID, newID, false)
		return 1
	}
	child := exec.Command(target, replaceConfirmFlag+nonce, replaceVersionFlag+version)
	child.Dir = filepath.Dir(target)
	DetachFromJob(child)
	if child.Start() != nil {
		recoverPortableTarget(target, backup, old, new, oldID, newID, false)
		return 1
	}
	defer child.Process.Release()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(child.Process.Pid))
	if err != nil {
		// Process may have exited before OpenProcess, or may still be alive
		// but unqueryable. Do not overwrite either one on an uncertain result.
		recoverPortableTarget(target, backup, old, new, oldID, newID, true)
		return 1
	}
	defer windows.CloseHandle(h)
	status, err := windows.WaitForMultipleObjects([]windows.Handle{h, healthy}, false, uint32(UpdateStartupHealthTimeout.Milliseconds()))
	if err == nil && status == windows.WAIT_OBJECT_0+1 && portableProcessRunning(h) {
		if portableFileMatches(backup, old, oldID) {
			_ = os.Remove(backup)
		}
		return 0
	}
	recoverPortableTarget(target, backup, old, new, oldID, newID, !portableIsSignaled(h, 0))
	return 1
}

func portableReplaceFile(target, next, backup string) error {
	var b *uint16
	if backup != "" {
		b = windowsPath(backup)
	}
	ok, _, err := portableReplaceProc.Call(uintptr(unsafe.Pointer(windowsPath(target))),
		uintptr(unsafe.Pointer(windowsPath(next))), uintptr(unsafe.Pointer(b)), 0, 0, 0)
	if ok == 0 {
		return err
	}
	return nil
}

func startPortableNormal(target string) error {
	cmd := exec.Command(target)
	cmd.Dir = filepath.Dir(target)
	DetachFromJob(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func recoverPortableTarget(target, backup, old, new string, oldID, newID portableFileID, childPossiblyRunning bool) {
	if !childPossiblyRunning && portableFileMatches(backup, old, oldID) {
		if _, err := os.Lstat(target); os.IsNotExist(err) {
			_ = windows.MoveFileEx(windowsPath(backup), windowsPath(target), windows.MOVEFILE_WRITE_THROUGH)
		} else if portableFileMatches(target, new, newID) {
			_ = portableReplaceFile(target, backup, "")
		}
	}
	if !childPossiblyRunning && portableFileMatches(target, old, oldID) {
		if startRestoredPortable(target) {
			return // The restored process reports the rollback and cleans up after we exit.
		}
		// A failed cleanup handoff must not prevent starting the restored app.
		if startPortableNormal(target) == nil {
			portableUpdateWarning("새 버전이 시작하지 못해 이전 버전으로 돌아왔어요.")
			return
		}
		portableUpdateWarning("이전 실행 파일을 보존했어요. 치지직 독을 다시 실행해 주세요.")
		return
	}
	if portableFileMatches(backup, old, oldID) {
		portableUpdateWarning(fmt.Sprintf("새 버전의 시작을 확인하지 못했어요. 복구하려면 치지직 독을 종료하고 백업을 기존 EXE 위치에 복사해 주세요.\n\n백업: %s\n기존 EXE: %s", backup, target))
		return
	}
	portableUpdateWarning("포터블 업데이트를 끝내지 못했어요. 현재 경로의 파일을 확인해 주세요.")
}

const portableRollbackParentEnv = "CHZZK_DOCK_PORTABLE_ROLLBACK_PARENT"

// Pass a real parent-process handle, not a caller-selected cleanup path. Keeping
// it inherited also works if the helper exits before the restored app initializes.
func startRestoredPortable(target string) bool {
	var parent windows.Handle
	self := windows.CurrentProcess()
	if windows.DuplicateHandle(self, self, self, &parent,
		windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, true, 0) != nil {
		return false
	}
	defer windows.CloseHandle(parent)
	selfPath, err := os.Executable()
	if err != nil {
		return false
	}
	image, _, err := openPortableUpdateFile(selfPath)
	if err != nil {
		return false
	}
	defer image.Close()
	fh := windows.Handle(image.Fd())
	if windows.SetHandleInformation(fh, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT) != nil {
		return false
	}
	cmd := exec.Command(target)
	cmd.Dir = filepath.Dir(target)
	cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d,%d", portableRollbackParentEnv, parent, fh))
	cmd.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(parent), syscall.Handle(fh)}}
	DetachFromJob(cmd)
	if cmd.Start() != nil {
		return false
	}
	_ = cmd.Process.Release()
	return true
}

// Called before normal startup spawns any children. Never allow an environment
// value to name a file to delete: derive the helper path from the actual parent.
func FinishPortableRollback() {
	arg, ok := os.LookupEnv(portableRollbackParentEnv)
	if !ok {
		return
	}
	_ = os.Unsetenv(portableRollbackParentEnv)
	procArg, fileArg, split := strings.Cut(arg, ",")
	parent, err := portableHandleArg(procArg)
	fh, fileErr := portableHandleArg(fileArg)
	if !split || err != nil || fileErr != nil || parent == fh || !IsPortable() || windows.GetCurrentProcessToken().IsElevated() {
		return
	}
	pid, err := windows.GetProcessId(parent)
	if err != nil || pid == 0 || int(pid) != os.Getppid() {
		return
	}
	defer windows.CloseHandle(parent)
	if windows.SetHandleInformation(parent, windows.HANDLE_FLAG_INHERIT, 0) != nil {
		return
	}
	// QueryFullProcessImageName cannot identify a process that already exited;
	// the inherited open image file still identifies and pins its original name.
	helper, e1 := rollbackHelperImage(parent, fh)
	if e1 != nil {
		return
	}
	target, err := os.Executable()
	if err != nil || windows.SetHandleInformation(fh, windows.HANDLE_FLAG_INHERIT, 0) != nil {
		windows.CloseHandle(fh)
		return
	}
	switch cleanupRestoredPortableHelper(target, os.NewFile(uintptr(fh), helper), parent) {
	case os.ErrInvalid:
		return
	case nil:
		go portableUpdateWarning("새 버전이 시작하지 못해 이전 버전으로 돌아왔어요.")
	default:
		go portableUpdateWarning("이전 버전으로 돌아왔어요. 임시 업데이트 폴더는 정리하지 못했어요.")
	}
}

func rollbackHelperImage(parent, fh windows.Handle) (string, error) {
	var path [32768]uint16
	n, err := windows.GetFinalPathNameByHandle(fh, &path[0], uint32(len(path)), 0)
	if err != nil || n == 0 || n >= uint32(len(path)) {
		return "", errPortableApply
	}
	helper := strings.TrimPrefix(windows.UTF16ToString(path[:n]), `\\?\`)
	// The process can exit between querying its image and checking its state.
	if actual, err := windowsImageOf(parent); err == nil {
		if !portableImageMatchesHandle(actual, fh) {
			return "", errPortableApply
		}
	} else if !portableIsSignaled(parent, 0) {
		return "", errPortableApply
	}
	return helper, nil
}

// Windows may report a long or an 8.3 path for the same executable.
func portableImageMatchesHandle(path string, fh windows.Handle) bool {
	image, actualID, err := openPortableUpdateFile(path)
	if err != nil {
		return false
	}
	defer image.Close()
	expectedID, err := portableFileIdentity(fh)
	return err == nil && actualID == expectedID
}

// Only remove the verified copy of the restored EXE after the real helper exits.
// File identity and contents are rechecked on the same handle used for deletion.
func cleanupRestoredPortableHelper(target string, before *os.File, parent windows.Handle) error {
	defer func() {
		if before != nil {
			before.Close()
		}
	}()
	helper := before.Name()
	dir := filepath.Dir(helper)
	if filepath.Base(helper) != portableHelperName ||
		portableStageSession(target, filepath.Join(dir, portableStageName)) == "" {
		return os.ErrInvalid
	}
	_, unlock, err := lockOBSPath(filepath.Dir(dir), true)
	if err != nil {
		return errPortableApply
	}
	defer unlock()
	original, _, err := openPortableUpdateFile(target)
	if err != nil {
		return errPortableApply
	}
	defer original.Close()
	old, err := fileSHA256(original)
	if err != nil {
		return errPortableApply
	}
	id, err := portableFileIdentity(windows.Handle(before.Fd()))
	if err != nil {
		return err
	}
	digest, err := fileSHA256(before)
	if err != nil || old != digest || !portableIsSignaled(parent, 5000) {
		return errPortableApply
	}
	// The original helper has exited and released its stage-directory pin. Pin
	// this exact directory now; its delete disposition only succeeds when empty.
	dh, err := windows.CreateFile(windowsPath(dir), windows.FILE_READ_ATTRIBUTES|windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return errPortableApply
	}
	defer windows.CloseHandle(dh)
	var inf windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(dh, &inf) != nil ||
		inf.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != windows.FILE_ATTRIBUTE_DIRECTORY {
		return errPortableApply
	}
	before.Close()
	before = nil
	f, currentID, err := openPortableUpdateFileWithAccess(helper, windows.GENERIC_READ|windows.DELETE)
	if err != nil {
		return errPortableApply
	}
	digest, err = fileSHA256(f)
	deleted := err == nil && currentID == id && digest == old && discardOBSFile(windows.Handle(f.Fd())) == nil
	f.Close()
	if !deleted {
		return errPortableApply
	}
	_ = discardOBSFile(dh) // Never removes a retained backup or unrelated file.
	return nil
}

func portableUpdateWarning(text string) {
	_, _ = windows.MessageBox(0, windowsPath(text), windowsPath("치지직 OBS 독 업데이트"), windows.MB_OK|windows.MB_ICONWARNING)
}

// After the normal portable app confirms health, remove only the exact
// transient helper once Windows releases its executable image. Never clean a
// retained backup, staged executable, Data or another application's files.
func CleanupPortableUpdateHelper(arg string) {
	nonce, ok := strings.CutPrefix(arg, replaceConfirmFlag)
	if !IsPortable() || !ok || !validSession(nonce) {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cleanupPortableRuntimeHelper(filepath.Join(filepath.Dir(exe), portableUpdatePrefix+nonce))
}

func cleanupPortableRuntimeHelper(dir string) {
	helper := filepath.Join(dir, portableHelperName)
	for i := 0; i < 80; i++ {
		_, unlock, e := lockOBSPath(dir, true)
		if e != nil {
			return
		}
		f, _, e := openPortableUpdateFile(helper)
		if e == nil {
			f.Close()
			e = os.Remove(helper)
		}
		unlock()
		if e == nil || os.IsNotExist(e) {
			_ = os.Remove(dir)
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}
