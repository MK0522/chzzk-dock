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
		if !core.LocalWindowsPath(v) || filepath.Dir(v) == v || (path != "" && !strings.EqualFold(path, v)) {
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
	if !core.LocalWindowsPath(exe) || !strings.EqualFold(filepath.Ext(exe), ".exe") {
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

// CheckElevated reports whether the current process is elevated; E2E tests may override it.
var CheckElevated = func() bool { return windows.GetCurrentProcessToken().IsElevated() }

func currentUpdateRoute(capable bool) (updateRoute, error) {
	exe, e := os.Executable()
	if e != nil {
		return updateRoute{}, errUpdateLocation
	}
	// Canonical path and single-link file identity must agree before routing.
	canonical, release, e := core.LockFilePath(exe, false)
	if e != nil {
		return updateRoute{}, errUpdateLocation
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
