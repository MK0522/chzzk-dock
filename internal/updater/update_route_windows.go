package updater

import (
	"chzzk-dock/internal/core"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const setupAssetName = "chzzk-dock-setup.exe"
const replaceConfirmFlag = "--chzzk-update-confirm="
const replaceVersionFlag = "--chzzk-update-version="
const uninstallRecord = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{C8B3E4D1-0A8F-4D3B-9A2E-4F8A3B1C5D7E}_is1`

var errReplaceNoShutdown = errors.New("현재 앱을 정상 종료할 수 없어 실행 파일 업데이트를 진행하지 않았어요.")
var errReplaceNotReady = errors.New("설치기가 교체 대상을 확인하지 못했어요. 현재 파일과 실행 상태를 유지합니다.")

var (
	errUpdateLocation         = errors.New("실행 파일과 설치 위치를 확인하지 못했어요. 최신 설치 파일을 직접 받아 다시 설치해 주세요.")
	errUpdateDuplicateInstall = errors.New("설치 기록이 두 군데에 겹쳐 있어요. 제어판에서 기존 버전을 지운 뒤 다시 설치해 주세요.")
	errUpdateReparsePath      = errors.New("OneDrive나 연결 폴더에서는 자동 업데이트할 수 없어요. 일반 폴더로 옮겨서 실행해 주세요.")
	errUpdateNonLocalDrive    = errors.New("네트워크 드라이브에서는 자동 업데이트할 수 없어요. 내 PC의 일반 폴더로 옮겨서 실행해 주세요.")
	errUpdateRegistryRead     = errors.New("설치 기록을 읽지 못했어요. 최신 설치 파일을 직접 받아 다시 설치해 주세요.")
	errUpdateExeAccess        = errors.New("실행 파일을 확인하지 못했어요. 앱을 껐다 다시 켜거나 최신 설치 파일로 다시 설치해 주세요.")
	errReplaceUnavailable     = errors.New("이 릴리스는 옮긴 EXE의 제자리 업데이트를 지원하지 않아요. 현재 파일을 유지합니다.")
)

func classifyLocationError(reason string, err error) error {
	core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=%s, err=%v)", reason, err)
	switch {
	case errors.Is(err, core.ErrReparsePath):
		return errUpdateReparsePath
	case errors.Is(err, core.ErrNonLocalDrive):
		return errUpdateNonLocalDrive
	default:
		return errUpdateLocation
	}
}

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
	force    bool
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
			return "", false, fmt.Errorf("registry value %s invalid: %w", name, errUpdateRegistryRead)
		}
		v = strings.TrimRight(v, `\`)
		if pathErr := core.CheckLocalWindowsPath(v); pathErr != nil {
			return "", false, pathErr
		}
		if filepath.Dir(v) == v || (path != "" && !strings.EqualFold(path, v)) {
			return "", false, fmt.Errorf("registry path mismatch: %w", errUpdateRegistryRead)
		}
		path = v
	}
	if path == "" {
		return "", false, errUpdateRegistryRead
	}
	return path, true, nil
}

func selectUpdateRoute(exe string, lookup installLookup, capable, elevated bool) (updateRoute, error) {
	if err := core.CheckLocalWindowsPath(exe); err != nil {
		return updateRoute{}, classifyLocationError("exe_path", err)
	}
	if !strings.EqualFold(filepath.Ext(exe), ".exe") {
		return updateRoute{}, classifyLocationError("exe_ext", errors.New("not an exe"))
	}
	var installs []installation
	for _, hive := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, view := range []uint32{registry.WOW64_32KEY, registry.WOW64_64KEY} {
			path, ok, e := lookup(hive, view)
			if e != nil {
				if errors.Is(e, core.ErrReparsePath) || errors.Is(e, core.ErrNonLocalDrive) {
					return updateRoute{}, classifyLocationError("registry_path", e)
				}
				core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=registry_read_failed, err=%v)", e)
				return updateRoute{}, errUpdateRegistryRead
			}
			if !ok {
				continue
			}
			installs = append(installs, installation{path, hive == registry.LOCAL_MACHINE})
		}
	}
	// Prefer the installation entry that matches the currently running executable.
	var matched *installation
	for i := range installs {
		inst := installs[i]
		candidate := filepath.Join(inst.root, "chzzk-dock.exe")
		if !strings.EqualFold(candidate, exe) {
			continue
		}
		a, e := os.Stat(exe)
		if e != nil {
			core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=stat_exe_failed, err=%v)", e)
			return updateRoute{}, errUpdateExeAccess
		}
		b, e := os.Stat(candidate)
		if e != nil || !os.SameFile(a, b) {
			core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=stat_mismatch, err=%v)", e)
			return updateRoute{}, errUpdateExeAccess
		}
		if matched != nil && matched.machine != inst.machine {
			core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=registry_scope_conflict_same_exe, path=%s)", inst.root)
			return updateRoute{}, errUpdateDuplicateInstall
		}
		matched = &installs[i]
	}
	if matched != nil {
		return updateRoute{target: exe, machine: matched.machine}, nil
	}
	if len(installs) > 1 {
		first := installs[0]
		for _, inst := range installs[1:] {
			if first.machine != inst.machine || !strings.EqualFold(first.root, inst.root) {
				core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=registry_scope_conflict, machine_prev=%v, machine_cur=%v)", first.machine, inst.machine)
				return updateRoute{}, errUpdateDuplicateInstall
			}
		}
	}
	if !capable {
		return updateRoute{}, errReplaceUnavailable
	}
	if elevated {
		return updateRoute{}, errors.New("옮긴 EXE는 일반 사용자 권한으로 실행한 뒤 업데이트해 주세요.")
	}
	return updateRoute{target: exe, replace: true}, nil
}

// CheckElevated reports whether the current process is elevated; E2E tests may override it.
var CheckElevated = func() bool { return windows.GetCurrentProcessToken().IsElevated() }

func currentUpdateRoute(capable bool) (updateRoute, error) {
	exe, e := os.Executable()
	if e != nil {
		core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=os_executable_failed, err=%v)", e)
		return updateRoute{}, errUpdateExeAccess
	}
	// Canonical path and single-link file identity must agree before routing.
	canonical, release, e := core.LockFilePath(exe, false)
	if e != nil {
		if errors.Is(e, core.ErrReparsePath) || errors.Is(e, core.ErrNonLocalDrive) {
			return updateRoute{}, classifyLocationError("lock_exe_path", e)
		}
		core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=lock_exe_failed, err=%v)", e)
		return updateRoute{}, errUpdateExeAccess
	}
	defer release()
	f, err := openSingleLinkEXE(canonical)
	if err != nil {
		return updateRoute{}, err
	}
	defer f.Close()
	elevated := CheckElevated()
	if core.IsPortable() {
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
		core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=open_exe_failed, err=%v)", err)
		return nil, errUpdateExeAccess
	}
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &fi); err != nil || fi.NumberOfLinks != 1 {
		f.Close()
		core.LogWarn("[Updater] 업데이트 경로 확인 실패 (reason=hardlink_count, links=%d, err=%v)", fi.NumberOfLinks, err)
		return nil, errUpdateExeAccess
	}
	return f, nil
}

func normalizeReplaceTag(tag string) string {
	version := strings.TrimPrefix(tag, "v")
	if !core.ReleaseVersion.MatchString(version) {
		return ""
	}
	return version
}

func validSession(s string) bool {
	b, e := hex.DecodeString(s)
	return len(b) == 16 && e == nil && strings.ToLower(s) == s
}
func replaceArgs(r updateRoute, pid int, digest, nonce, version string) ([]string, error) {
	if r.force {
		return nil, nil
	}
	if !r.replace {
		scope := "/CURRENTUSER"
		if r.machine {
			scope = "/ALLUSERS"
		}
		return []string{"/SILENT", "/SP-", scope}, nil
	}
	digest = normalizeSHA256Hex(digest)
	if r.machine || !core.LocalWindowsPath(r.target) || !strings.EqualFold(filepath.Ext(r.target), ".exe") ||
		pid < 1 || digest == "" || !validSession(nonce) || !core.ReleaseVersion.MatchString(version) {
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
	locked, unlock, e := core.LockFilePath(installer, false)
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
		old, release, e := core.LockFilePath(current.target, false)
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
		ready, e = windows.CreateEvent(nil, 1, 0, core.WindowsExtendedPath(`Local\ChzzkReplaceReady-`+nonce))
		if ready != 0 {
			defer windows.CloseHandle(ready)
		}
		if e != nil {
			return errors.New("업데이트 확인 채널을 열지 못했어요.")
		}
		proceed, e = windows.CreateEvent(nil, 1, 0, core.WindowsExtendedPath(`Local\ChzzkReplaceProceed-`+nonce))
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
	core.DetachFromJob(cmd)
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
	_, err := core.WithLockedSettings(func(_ string, settings core.AppSettings) (core.AppSettings, error) {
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
	if !ok || !core.ReleaseVersion.MatchString(expected) || normalizeReplaceTag(appVersion) != expected {
		return errors.New("실행한 독의 버전이 요청된 업데이트 버전과 다릅니다.")
	}
	h, e := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, core.WindowsExtendedPath(`Local\ChzzkReplaceHealthy-`+nonce))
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
