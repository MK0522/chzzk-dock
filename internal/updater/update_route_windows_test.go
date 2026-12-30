package updater

import (
	"archive/zip"
	"bytes"
	"chzzk-dock/internal/core"
	"context"
	"crypto/sha256"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func mockRegisteredRoute(bool) (updateRoute, error) {
	p, e := os.Executable()
	return updateRoute{target: p}, e
}

func TestManualSetupProgress(t *testing.T) {
	p := UpdateProgress{Force: true, Version: "v2.0.0", Channel: "stable"}
	p.setDownload(50, 100, 50, 20)
	if !p.Active || !p.Force || p.Version != "v2.0.0" || p.Channel != "stable" || p.Percent != 50 {
		t.Fatal(p)
	}
	args, err := replaceArgs(updateRoute{force: true}, 0, "", "", "")
	if err != nil || len(args) != 0 {
		t.Fatalf("interactive installer args: %v %v", args, err)
	}
}

func TestUpdateOfferRequiresUsableInstaller(t *testing.T) {
	info := UpdateInfo{HasUpdate: true, ShouldPrompt: true, DownloadURL: "https://example.invalid/setup", AssetDigest: strings.Repeat("a", 64)}
	moved := func(capable bool) (updateRoute, error) {
		if !capable {
			return updateRoute{}, errReplaceUnavailable
		}
		return updateRoute{replace: true}, nil
	}
	if got := availableUpdate(info, moved); got.HasUpdate || got.ShouldPrompt || !got.CanForceInstall || got.UnavailableReason != errReplaceUnavailable.Error() {
		t.Fatalf("unsupported replacement offered: %+v", got)
	}
	portableInfo := info
	portableInfo.Portable = true
	if got := availableUpdate(portableInfo, moved); got.HasUpdate || got.ShouldPrompt || got.CanForceInstall {
		t.Fatalf("portable should not allow force installer: %+v", got)
	}
	if got := availableUpdate(info, mockRegisteredRoute); !got.HasUpdate || !got.ShouldPrompt || got.CanForceInstall {
		t.Fatalf("registered installation blocked: %+v", got)
	}
	info.replaceCapable = true
	if got := availableUpdate(info, moved); !got.HasUpdate || !got.ShouldPrompt || got.CanForceInstall {
		t.Fatalf("supported replacement blocked: %+v", got)
	}
	info.AssetDigest = ""
	if got := availableUpdate(info, mockRegisteredRoute); got.HasUpdate || got.ShouldPrompt || got.CanForceInstall || got.UnavailableReason == "" {
		t.Fatalf("unverified installer offered: %+v", got)
	}
}

func TestOfficialSetupAssetEnablesReplacement(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	a := setupAsset{
		Name: setupAssetName, Size: 5, Digest: sha,
		URL: "https://github.com/MK0522/chzzk-dock/releases/download/v1.0.0/" + setupAssetName,
	}
	if !a.supportsReplacement("v1.0.0") {
		t.Fatal("official installer should be accepted without a label")
	}
	cases := []func(*setupAsset){func(x *setupAsset) { x.Name = "other-setup.exe" }, func(x *setupAsset) { x.Size = 0 }, func(x *setupAsset) { x.Digest = "sha256:" + strings.Repeat("g", 64) }, func(x *setupAsset) { x.URL += "?redirect=1" }, func(x *setupAsset) { x.URL = strings.Replace(x.URL, "v1.0.0", "v1.0.1", 1) }}
	for _, mutate := range cases {
		x := a
		mutate(&x)
		if x.supportsReplacement("v1.0.0") {
			t.Fatalf("bad capability: %+v", x)
		}
	}
	if _, ok := selectNamedUpdateAsset([]setupAsset{a, a}, setupAssetName); ok {
		t.Fatal("duplicate asset")
	}
	if _, ok := selectNamedUpdateAsset([]setupAsset{{Name: "chzzk-dock-setup-old.exe"}}, setupAssetName); ok {
		t.Fatal("substring installer")
	}
}

func TestSelectUpdateRoute(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "chzzk-dock.exe")
	if err := os.WriteFile(target, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(dir, "바탕 화면", "renamed dock.exe")
	lookup := func(h registry.Key, _ uint32) (string, bool, error) { return dir, h == registry.CURRENT_USER, nil }
	noReg := func(registry.Key, uint32) (string, bool, error) { return "", false, nil }
	denied := func(registry.Key, uint32) (string, bool, error) { return "", false, os.ErrPermission }
	multiple := func(registry.Key, uint32) (string, bool, error) { return dir, true, nil }
	machine := func(h registry.Key, _ uint32) (string, bool, error) { return dir, h == registry.LOCAL_MACHINE, nil }
	views := func(h registry.Key, v uint32) (string, bool, error) {
		if h != registry.CURRENT_USER {
			return "", false, nil
		}
		if v == registry.WOW64_32KEY {
			return dir, true, nil
		}
		return filepath.Join(dir, "other"), true, nil
	}
	otherDir := t.TempDir()
	otherTarget := filepath.Join(otherDir, "chzzk-dock.exe")
	if err := os.WriteFile(otherTarget, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	dualDiffDirs := func(h registry.Key, _ uint32) (string, bool, error) {
		if h == registry.CURRENT_USER {
			return dir, true, nil
		}
		return otherDir, true, nil
	}
	reparse := func(registry.Key, uint32) (string, bool, error) { return "", false, core.ErrReparsePath }
	nonLocal := func(registry.Key, uint32) (string, bool, error) { return "", false, core.ErrNonLocalDrive }
	for _, c := range []struct {
		name, path                       string
		lookup                           installLookup
		capable, elevated, replace, fail bool
		wantErr                          error
	}{
		{"registered legacy", target, lookup, false, false, false, false, nil},
		{"ordinary", target, lookup, true, false, false, false, nil},
		{"moved", moved, lookup, true, false, true, false, nil},
		{"no record", moved, noReg, true, false, true, false, nil},
		{"legacy moved", moved, lookup, false, false, false, true, errReplaceUnavailable},
		{"elevated copy", moved, lookup, true, true, false, true, nil},
		{"unknown", moved, denied, true, false, false, true, errUpdateRegistryRead},
		{"duplicate scopes", target, multiple, true, false, false, true, errUpdateDuplicateInstall},
		{"ambiguous views", target, views, true, false, false, false, nil},
		{"dual diff dirs cur", target, dualDiffDirs, true, false, false, false, nil},
		{"dual diff dirs machine", otherTarget, dualDiffDirs, true, false, false, false, nil},
		{"conflict moved exe", moved, views, true, false, false, true, errUpdateDuplicateInstall},
		{"registry reparse", target, reparse, true, false, false, true, errUpdateReparsePath},
		{"registry non-local", target, nonLocal, true, false, false, true, errUpdateNonLocalDrive},
		{"machine install", target, machine, true, false, false, false, nil},
		{"relative", "bad.exe", noReg, true, false, false, true, errUpdateLocation},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, e := selectUpdateRoute(c.path, c.lookup, c.capable, c.elevated)
			if (e != nil) != c.fail || r.replace != c.replace || e == nil && r.target != c.path {
				t.Fatalf("route=%+v err=%v", r, e)
			}
			if c.wantErr != nil && !errors.Is(e, c.wantErr) {
				t.Fatalf("want err %v, got %v", c.wantErr, e)
			}
		})
	}
}
func TestReplaceInstallerArguments(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "두 칸.exe")
	d, n := strings.Repeat("a", 64), strings.Repeat("b", 32)
	args, e := replaceArgs(updateRoute{target: dst, replace: true}, 123, d, n, "1.2.3-rc1")
	if e != nil || !slices.Contains(args, "/CHZZKTARGET="+dst) || !slices.Contains(args, "/CHZZKOLDPID=123") || !slices.Contains(args, "/CHZZKOLDSHA256="+d) || !slices.Contains(args, "/CHZZKSESSION="+n) || !slices.Contains(args, "/CHZZKNEWVERSION=1.2.3-rc1") {
		t.Fatal(args, e)
	}
	if _, e := replaceArgs(updateRoute{target: dst, replace: true}, 123, d, n, "v1.2.3"); e == nil {
		t.Fatal("update version was not normalized")
	}
	for _, s := range args {
		if strings.HasPrefix(s, "/DIR=") {
			t.Fatal("directory override")
		}
	}
	if _, e := replaceArgs(updateRoute{target: dst, replace: true}, 0, d, n, "1.2.3"); e == nil {
		t.Fatal("pid")
	}
	if _, e := replaceArgs(updateRoute{target: dst, replace: true}, 12, "bad", n, "1.2.3"); e == nil {
		t.Fatal("hash")
	}
	if _, e := replaceArgs(updateRoute{target: dst, replace: true}, 12, d, strings.ToUpper(n), "1.2.3"); e == nil {
		t.Fatal("noncanonical nonce")
	}
	if a, e := replaceArgs(updateRoute{target: dst, machine: true}, 12, d, n, ""); e != nil || !slices.Contains(a, "/ALLUSERS") {
		t.Fatal(a, e)
	}
	if a, e := replaceArgs(updateRoute{target: dst}, 12, d, n, ""); e != nil || !slices.Equal(a, []string{"/SILENT", "/SP-", "/CURRENTUSER"}) {
		t.Fatal(a, e)
	}
	if a, e := replaceArgs(updateRoute{force: true}, 12, d, n, "1.2.3"); e != nil || len(a) != 0 {
		t.Fatalf("force args=%v err=%v", a, e)
	}
}
func setupEvent(t *testing.T, name *uint16) windows.Handle {
	t.Helper()
	h, err := windows.CreateEvent(nil, 1, 0, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(h) })
	return h
}

func eventIsSet(t *testing.T, event windows.Handle) bool {
	t.Helper()
	status, err := windows.WaitForSingleObject(event, 0)
	if err != nil {
		t.Fatal(err)
	}
	return status == windows.WAIT_OBJECT_0
}

func TestInstallerRechecksPersistedChannel(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := core.SaveSettings(core.AppSettings{UpdateChannel: core.UpdateChannelRC}); err != nil {
		t.Fatal(err)
	}
	info := UpdateInfo{Channel: core.UpdateChannelRC, LatestVersion: "v1.2.3"}
	calls := 0
	start := func() error { calls++; return nil }
	if err := info.withCurrentChannel(start); err != nil || calls != 1 {
		t.Fatal("current approval was rejected", err)
	}
	// Simulate an independent writer without updating this process's cache.
	for _, data := range []string{`{"update_channel":"stable"}`, "broken"} {
		if err := os.WriteFile(core.SettingsFilePath(), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := info.withCurrentChannel(start); err == nil || calls != 1 {
			t.Fatal("installer started without a matching saved channel", err)
		}
	}
}

func TestReplacementProceedGate(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	info := UpdateInfo{Channel: core.UpdateChannelStable, LatestVersion: "v1.2.3"}
	t.Run("channel changed while setup was preparing", func(t *testing.T) {
		ready, child, proceed := setupEvent(t, nil), setupEvent(t, nil), setupEvent(t, nil)
		if windows.SetEvent(ready) != nil {
			t.Fatal("Ready")
		}
		stale := UpdateInfo{Channel: core.UpdateChannelRC, LatestVersion: "v1.2.3"}
		if err := stale.authorizeReplacement(ready, child, proceed, time.Now().Add(time.Second)); err == nil || eventIsSet(t, proceed) {
			t.Fatal("stale approval advanced replacement", err)
		}
	})
	t.Run("ready missed deadline", func(t *testing.T) {
		ready, child, proceed := setupEvent(t, nil), setupEvent(t, nil), setupEvent(t, nil)
		deadline := time.Now().Add(10 * time.Millisecond)
		if err := info.authorizeReplacement(ready, child, proceed, deadline); !errors.Is(err, errReplaceNotReady) {
			t.Fatal(err)
		}
		if err := windows.SetEvent(ready); err != nil {
			t.Fatal(err)
		}
		if eventIsSet(t, proceed) {
			t.Fatal("late Ready advanced replacement")
		}
		if err := info.authorizeReplacement(ready, child, proceed, deadline); !errors.Is(err, errReplaceNotReady) || eventIsSet(t, proceed) {
			t.Fatal("stale Ready advanced replacement", err)
		}
	})
	t.Run("ready before deadline", func(t *testing.T) {
		ready, child, proceed := setupEvent(t, nil), setupEvent(t, nil), setupEvent(t, nil)
		if windows.SetEvent(ready) != nil {
			t.Fatal("Ready")
		}
		if err := info.authorizeReplacement(ready, child, proceed, time.Now().Add(time.Second)); err != nil || !eventIsSet(t, proceed) {
			t.Fatal("missing Proceed", err)
		}
	})
	t.Run("setup exited", func(t *testing.T) {
		ready, child, proceed := setupEvent(t, nil), setupEvent(t, nil), setupEvent(t, nil)
		if windows.SetEvent(ready) != nil || windows.SetEvent(child) != nil {
			t.Fatal("signals")
		}
		if err := info.authorizeReplacement(ready, child, proceed, time.Now().Add(time.Second)); !errors.Is(err, errReplaceNotReady) || eventIsSet(t, proceed) {
			t.Fatal("exited setup advanced replacement", err)
		}
	})
	t.Run("cannot intentionally shutdown", func(t *testing.T) {
		info := UpdateInfo{Channel: core.UpdateChannelStable, LatestVersion: "v1.2.3", replaceCapable: true}
		route := func(bool) (updateRoute, error) { return updateRoute{replace: true}, nil }
		if err := executeUpdate(info, nil, route); !errors.Is(err, errReplaceNoShutdown) {
			t.Fatal(err)
		}
	})
}

func TestUpdateHealthyHandshake(t *testing.T) {
	n := fmt.Sprintf("01%030x", os.Getpid())
	h := setupEvent(t, core.WindowsExtendedPath(`Local\ChzzkReplaceHealthy-`+n))
	args := []string{replaceConfirmFlag + n, replaceVersionFlag + "1.2.3-rc1"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	check := func(context.Context) bool { return true }
	if err := ConfirmUpdateStartup(ctx, args, "v1.2.2", check); err == nil || eventIsSet(t, h) {
		t.Fatal("confirmed wrong actual ProductVersion", err)
	}
	if err := ConfirmUpdateStartup(ctx, []string{replaceConfirmFlag + n}, "v1.2.3-rc1", check); err == nil || eventIsSet(t, h) {
		t.Fatal("confirmed without expected version", err)
	}
	short, stop := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer stop()
	if err := ConfirmUpdateStartup(short, args, "v1.2.3-rc1", func(context.Context) bool { return false }); err == nil || eventIsSet(t, h) {
		t.Fatal("confirmed permanent failure", err)
	}
	if err := ConfirmUpdateStartup(short, args, "v1.2.3-rc1", check); err == nil || eventIsSet(t, h) {
		t.Fatal("confirmed after expired deadline", err)
	}
	calls := 0
	if err := ConfirmUpdateStartup(ctx, args, "v1.2.3-rc1", func(context.Context) bool { calls++; return calls == 2 }); err != nil || calls != 2 || !eventIsSet(t, h) {
		t.Fatal("did not recover temporary failure", err, calls)
	}
}

func TestUpdateHealthPastFormer15SecondCutoff(t *testing.T) {
	if UpdateStartupHealthTimeout != 30*time.Second {
		t.Fatalf("new-app confirmation timeout = %v", UpdateStartupHealthTimeout)
	}
	n := fmt.Sprintf("02%030x", os.Getpid())
	h := setupEvent(t, core.WindowsExtendedPath(`Local\ChzzkReplaceHealthy-`+n))
	args := []string{replaceConfirmFlag + n, replaceVersionFlag + "1.2.3"}
	started := time.Now()
	// In short tests put the tray callback 20s into startup without sleeping.
	if testing.Short() {
		started = started.Add(-20 * time.Second)
	}
	ctx, cancel := context.WithDeadline(context.Background(), started.Add(UpdateStartupHealthTimeout))
	defer cancel()
	if !testing.Short() {
		// Exercise the event handshake after the old 15s cutoff in real time.
		timer := time.NewTimer(16 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			t.Fatal("startup budget expired before tray became ready")
		}
	}
	if err := ConfirmUpdateStartup(ctx, args, "v1.2.3", func(context.Context) bool { return true }); err != nil || !eventIsSet(t, h) {
		t.Fatal("healthy delayed startup was not signaled", err)
	}
}

func TestReplaceVersionNormalization(t *testing.T) {
	for text, want := range map[string]string{"v1.2.3": "1.2.3", "1.2.3": "1.2.3", "v1.2.3-alpha2": "1.2.3-alpha2", "v1.2.3-beta10": "1.2.3-beta10", "v1.2.3-rc1": "1.2.3-rc1", "vv1.2.3": "", "V1.2.3": "", "v1.2.3-beta.1": "", "v1.2.3-rc": "", "v1.2.3+metadata": "", "v1.2.3-α1": "", "1.2.3 ": "", "v" + strings.Repeat("1", 64) + ".2.3": ""} {
		if got := normalizeReplaceTag(text); got != want {
			t.Errorf("normalize(%q)=%q want %q", text, got, want)
		}
	}
}
func TestUpdaterRefusesUncertainBeforeShutdown(t *testing.T) {
	stopped := false
	e := executeUpdate(UpdateInfo{Channel: core.UpdateChannelStable, LatestVersion: "v1.2.3"}, func() { stopped = true }, func(bool) (updateRoute, error) { return updateRoute{}, errUpdateLocation })
	if !errors.Is(e, errUpdateLocation) || stopped {
		t.Fatal(e, stopped)
	}
}

func stagePortableFixture(path, stage, version string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return stagePortableUpdateEXE(f, stage, version)
}

func TestSelectPortableUpdateAsset(t *testing.T) {
	const tag = "v1.2.3-rc2"
	good := setupAsset{Name: portableUpdateAssetName, Size: 12345, Digest: "sha256:" + strings.Repeat("a", 64), URL: updateDownloadPrefix + tag + "/" + portableUpdateAssetName}
	if got, err := selectPortableUpdateAsset([]setupAsset{{Name: setupAssetName}, good}, tag); err != nil || got != good {
		t.Fatalf("selection=%+v, %v", got, err)
	}
	if portableAssetMatchesTag(good, "v1.2.4-rc2") {
		t.Fatal("asset for another release accepted")
	}
	bad := map[string]func(*setupAsset){
		"case mismatch":         func(a *setupAsset) { a.Name = strings.ToUpper(a.Name) },
		"versioned name":        func(a *setupAsset) { a.Name = "chzzk-dock-v1.2.3-portable-win-x64.zip" },
		"empty size":            func(a *setupAsset) { a.Size = 0 },
		"oversize":              func(a *setupAsset) { a.Size = portableUpdateMaxArchiveBytes + 1 },
		"invalid digest":        func(a *setupAsset) { a.Digest = "sha256:" + strings.Repeat("g", 64) },
		"missing digest scheme": func(a *setupAsset) { a.Digest = strings.Repeat("a", 64) },
		"http":                  func(a *setupAsset) { a.URL = strings.Replace(a.URL, "https", "http", 1) },
		"alternate host":        func(a *setupAsset) { a.URL = strings.Replace(a.URL, "github.com", "example.com", 1) },
		"alternate repo":        func(a *setupAsset) { a.URL = strings.Replace(a.URL, "MK0522", "other", 1) },
		"invalid tag":           func(a *setupAsset) { a.URL = strings.Replace(a.URL, tag, "vtest", 1) },
		"query":                 func(a *setupAsset) { a.URL += "?file=bad.zip" },
		"fragment":              func(a *setupAsset) { a.URL += "#foo" },
		"nested asset path":     func(a *setupAsset) { a.URL = strings.Replace(a.URL, tag, tag+"/extra", 1) },
	}
	for name, change := range bad {
		t.Run(name, func(t *testing.T) {
			a := good
			change(&a)
			if _, err := selectPortableUpdateAsset([]setupAsset{a}, tag); err == nil {
				t.Fatalf("unexpectedly accepted %+v", a)
			}
		})
	}
	upper := good
	upper.Name = strings.ToUpper(upper.Name)
	for _, assets := range [][]setupAsset{{good, good}, {good, upper}, {upper, good}} {
		if _, err := selectPortableUpdateAsset(assets, tag); err == nil {
			t.Fatalf("ambiguous assets accepted: %+v", assets)
		}
	}
}

type portableFixtureEntry struct {
	name string
	data []byte
	mode os.FileMode
}

func makePortableUpdateZIP(t *testing.T, dir string, entries []portableFixtureEntry) string {
	t.Helper()
	path := filepath.Join(dir, "fixture.zip")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z := zip.NewWriter(f)
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		header.SetMode(e.mode)
		w, e2 := z.CreateHeader(header)
		if e2 != nil {
			t.Fatal(e2)
		}
		if _, e2 = w.Write(e.data); e2 != nil {
			t.Fatal(e2)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func buildVersionBlock(key string, value []byte, wType uint16, children ...[]byte) []byte {
	var b []byte
	b = append(b, 0, 0, 0, 0, 0, 0)
	binary.LittleEndian.PutUint16(b[4:6], wType)
	for _, u := range utf16.Encode([]rune(key + "\x00")) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	wValLen := uint16(len(value))
	if wType == 1 {
		wValLen = uint16(len(value) / 2)
	}
	binary.LittleEndian.PutUint16(b[2:4], wValLen)
	b = append(b, value...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	for _, c := range children {
		b = append(b, c...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	binary.LittleEndian.PutUint16(b[0:2], uint16(len(b)))
	return b
}

func utf16ZBytes(s string) []byte {
	var out []byte
	for _, u := range utf16.Encode([]rune(s + "\x00")) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

func fixturePortablePE(t *testing.T, machine, characteristics uint16, version, description string) []byte {
	t.Helper()
	product := buildVersionBlock("ProductVersion", utf16ZBytes(version), 1)
	desc := buildVersionBlock("FileDescription", utf16ZBytes(description), 1)
	res := buildVersionBlock("VS_VERSION_INFO", make([]byte, 52), 0, buildVersionBlock("StringFileInfo", nil, 1, buildVersionBlock("041204B0", nil, 1, product, desc)))
	// Minimal synthetic metadata fixture, not a runnable application.
	const rsrcVA = 0x2000
	section := make([]byte, 88)
	for i := 0; i < 3; i++ {
		binary.LittleEndian.PutUint16(section[i*24+14:], 1)
	}
	binary.LittleEndian.PutUint32(section[16:], 16)
	binary.LittleEndian.PutUint32(section[20:], 0x80000018)
	binary.LittleEndian.PutUint32(section[40:], 1)
	binary.LittleEndian.PutUint32(section[44:], 0x80000030)
	binary.LittleEndian.PutUint32(section[64:], 0x0412)
	binary.LittleEndian.PutUint32(section[68:], 72)
	binary.LittleEndian.PutUint32(section[72:], rsrcVA+88)
	binary.LittleEndian.PutUint32(section[76:], uint32(len(res)))
	section = append(section, res...)
	const dataOffset = 512
	var out bytes.Buffer
	dos := make([]byte, 64)
	copy(dos, "MZ")
	binary.LittleEndian.PutUint32(dos[0x3c:], 64)
	out.Write(dos)
	out.WriteString("PE\x00\x00")
	opt := pe.OptionalHeader64{Magic: 0x20b, AddressOfEntryPoint: 0x1000, NumberOfRvaAndSizes: 16}
	var sec pe.SectionHeader32
	copy(sec.Name[:], ".rsrc")
	sec.VirtualAddress = rsrcVA
	sec.VirtualSize = uint32(len(section))
	sec.SizeOfRawData = uint32(len(section))
	sec.PointerToRawData = dataOffset
	for _, h := range []any{pe.FileHeader{Machine: machine, Characteristics: characteristics, NumberOfSections: 1, SizeOfOptionalHeader: uint16(binary.Size(opt))}, opt, sec} {
		if err := binary.Write(&out, binary.LittleEndian, h); err != nil {
			t.Fatal(err)
		}
	}
	out.Write(make([]byte, dataOffset-out.Len()))
	out.Write(section)
	return out.Bytes()
}

func TestUpdateLockAcceptsShortTempPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "runneradmin-test-directory")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	long, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	var buf [32768]uint16
	n, err := windows.GetShortPathName(core.WindowsExtendedPath(long), &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		t.Fatalf("GetShortPathName: %d, %v", n, err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, long) {
		t.Skip("8.3 names unavailable on this volume")
	}
	const file = "download.exe"
	if err := os.WriteFile(filepath.Join(long, file), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for label, name := range map[string]string{"stage": "", "download": file} {
		t.Run(label, func(t *testing.T) {
			got, release, err := core.LockFilePath(filepath.Join(short, name), name == "")
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if !strings.EqualFold(got, filepath.Join(long, name)) {
				t.Fatalf("unexpected locked path %q", got)
			}
		})
	}
}

func TestStagePortableUpdateEXE(t *testing.T) {
	const version = "1.2.3-rc2"
	good := fixturePortablePE(t, pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_EXECUTABLE_IMAGE, version, portableUpdateFileDescription)
	base := func() []portableFixtureEntry {
		return []portableFixtureEntry{
			{portableUpdateEXEName, good, 0600},
			{"LICENSE", []byte("license"), 0600},
			{"README.txt", []byte("readme"), 0600},
		}
	}
	t.Run("only writes staging path", func(t *testing.T) {
		dir := t.TempDir()
		zipPath := makePortableUpdateZIP(t, dir, base())
		stage := filepath.Join(dir, "new.bin")
		hash, err := stagePortableFixture(zipPath, stage, "v"+version)
		want := sha256.Sum256(good)
		if err != nil || hash != hex.EncodeToString(want[:]) {
			t.Fatalf("unexpected staged digest %q: %v", hash, err)
		}
		b, err := os.ReadFile(stage)
		if err != nil || !bytes.Equal(b, good) {
			t.Fatal("staged file did not match EXE entry", err)
		}
		items, err := os.ReadDir(dir)
		if err != nil || len(items) != 2 {
			t.Fatal("other entries were extracted", err)
		}
		if _, err = stagePortableFixture(zipPath, stage, version); err == nil {
			t.Fatal("replaced existing stage")
		}
		if b2, err := os.ReadFile(stage); err != nil || !bytes.Equal(b2, good) {
			t.Fatal("pre-existing stage was changed", err)
		}
	})
	for name, edit := range map[string]func([]portableFixtureEntry) []portableFixtureEntry{
		"unexpected extra": func(e []portableFixtureEntry) []portableFixtureEntry {
			return append(e, portableFixtureEntry{"extra.txt", []byte("extra"), 0600})
		},
		"missing":       func(e []portableFixtureEntry) []portableFixtureEntry { return e[:2] },
		"duplicate":     func(e []portableFixtureEntry) []portableFixtureEntry { e[2].name = e[0].name; return e },
		"case mismatch": func(e []portableFixtureEntry) []portableFixtureEntry { e[2].name = "readme.txt"; return e },
		"parent traversal": func(e []portableFixtureEntry) []portableFixtureEntry {
			e[0].name = "../" + portableUpdateEXEName
			return e
		},
		"nested layout": func(e []portableFixtureEntry) []portableFixtureEntry {
			e[0].name = "portable/" + portableUpdateEXEName
			return e
		},
		"symlink": func(e []portableFixtureEntry) []portableFixtureEntry { e[0].mode = os.ModeSymlink | 0600; return e },
		"oversized README": func(e []portableFixtureEntry) []portableFixtureEntry {
			e[2].data = make([]byte, portableUpdateMaxDocBytes+1)
			return e
		},
		"invalid PE": func(e []portableFixtureEntry) []portableFixtureEntry { e[0].data = []byte("not executable"); return e },
		"wrong version": func(e []portableFixtureEntry) []portableFixtureEntry {
			e[0].data = fixturePortablePE(t, pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_EXECUTABLE_IMAGE, "1.2.2", portableUpdateFileDescription)
			return e
		},
		"installed build": func(e []portableFixtureEntry) []portableFixtureEntry {
			e[0].data = fixturePortablePE(t, pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_EXECUTABLE_IMAGE, version, "CHZZK OBS Dock Server")
			return e
		},
		"wrong machine": func(e []portableFixtureEntry) []portableFixtureEntry {
			e[0].data = fixturePortablePE(t, pe.IMAGE_FILE_MACHINE_ARM64, pe.IMAGE_FILE_EXECUTABLE_IMAGE, version, portableUpdateFileDescription)
			return e
		},
		"DLL": func(e []portableFixtureEntry) []portableFixtureEntry {
			e[0].data = fixturePortablePE(t, pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_EXECUTABLE_IMAGE|pe.IMAGE_FILE_DLL, version, portableUpdateFileDescription)
			return e
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			zipPath := makePortableUpdateZIP(t, dir, edit(base()))
			stage := filepath.Join(dir, "new.bin")
			if _, err := stagePortableFixture(zipPath, stage, version); err == nil {
				t.Fatal("invalid archive staged")
			}
			if _, err := os.Lstat(stage); !os.IsNotExist(err) {
				t.Fatalf("stage not cleaned up: %v", err)
			}
		})
	}
}

func TestStagePortableUpdateChecksCRC(t *testing.T) {
	dir := t.TempDir()
	zipPath := makePortableUpdateZIP(t, dir, []portableFixtureEntry{
		{portableUpdateEXEName, fixturePortablePE(t, pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_EXECUTABLE_IMAGE, "1.2.3", portableUpdateFileDescription), 0600},
		{"LICENSE", []byte("license"), 0600}, {"README.txt", []byte("readme"), 0600},
	})
	// Corrupt just the executable's central-directory CRC, not its PE data.
	data, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	index := bytes.LastIndex(data, []byte("PK\x05\x06"))
	if index < 0 {
		t.Fatal("ZIP fixture end record missing")
	}
	cent := int(binary.LittleEndian.Uint32(data[index+16:]))
	if string(data[cent:cent+4]) != "PK\x01\x02" {
		t.Fatal("ZIP fixture entry missing")
	}
	data[cent+16] ^= 1
	if err = os.WriteFile(zipPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(dir, "new.bin")
	if _, err = stagePortableFixture(zipPath, stage, "1.2.3"); err == nil {
		t.Fatal("bad checksum accepted")
	}
	if _, err = os.Lstat(stage); !os.IsNotExist(err) {
		t.Fatalf("stage not cleaned up: %v", err)
	}
}

func TestPortableApplyOnlySelectedFileChanges(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "RENAMED.exe")
	dir := filepath.Join(root, portableUpdatePrefix+"0123456789abcdef0123456789abcdef")
	stage := filepath.Join(dir, portableStageName)
	backup := filepath.Join(dir, portableBackupName)
	other := filepath.Join(root, "unrelated.exe")
	data := filepath.Join(root, "Data", "settings.json")
	for _, dir := range []string{dir, filepath.Dir(data)} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, contents := range map[string]string{target: "current", stage: "new", other: "other", data: "settings"} {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fingerprint := func(path string) (string, portableFileID) {
		t.Helper()
		f, id, err := openPortableUpdateFile(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		hash, err := fileSHA256(f)
		if err != nil {
			t.Fatal(err)
		}
		return hash, id
	}
	oldHash, oldID := fingerprint(target)
	newHash, newID := fingerprint(stage)
	if portableStageSession(target, stage) == "" || portableStageSession(target, other) != "" {
		t.Fatal("only the agreed private directory and exact stage basename may be used")
	}
	if err := portableReplaceFile(target, stage, backup); err != nil {
		t.Fatal(err)
	}
	if !portableFileMatches(backup, oldHash, oldID) || !portableFileMatches(target, newHash, newID) {
		t.Fatal("replacement did not preserve old/new identities")
	}
	if err := portableReplaceFile(target, backup, ""); err != nil || !portableFileMatches(target, oldHash, oldID) {
		t.Fatalf("rollback did not restore original: %v", err)
	}
	for path, want := range map[string]string{other: "other", data: "settings"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("update touched %s: %q (%v)", path, got, err)
		}
	}
	link := filepath.Join(root, "hardlink.exe")
	if err := os.Link(target, link); err != nil {
		t.Logf("volume lacks hardlinks: %v", err)
	} else if f, _, err := openPortableUpdateFile(target); err == nil {
		f.Close()
		t.Fatal("multi-link update target was accepted")
	}
}

func TestPortableApplyConsentGate(t *testing.T) {
	const probe = "CHZZK_PORTABLE_CONSENT_TEST"
	if os.Getenv(probe) == "child" {
		handles := os.Args[len(os.Args)-3:]
		parent, e1 := portableHandleArg(handles[0])
		ready, e2 := portableHandleArg(handles[1])
		proceed, e3 := portableHandleArg(handles[2])
		if e1 != nil || e2 != nil || e3 != nil {
			t.Fatal("invalid inherited handles")
		}
		pid, err := windows.GetProcessId(parent)
		if err != nil || int(pid) != os.Getppid() || !portableProcessRunning(parent) {
			t.Fatal("inherited parent is not the actual living parent")
		}
		if portableHasConsent(proceed, parent, 100) || windows.SetEvent(ready) != nil ||
			!portableHasConsent(proceed, parent, 3000) {
			t.Fatal("delayed explicit consent not observed")
		}
		return
	}
	ready, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(ready)
	proceed, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(proceed)
	exit, err := windows.CreateEvent(nil, 1, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(exit)
	if portableHasConsent(proceed, exit, 0) {
		t.Fatal("parent exit alone authorized replacement")
	}
	var inherited []syscall.Handle
	for i, h := range []windows.Handle{windows.CurrentProcess(), ready, proceed} {
		var out windows.Handle
		access := []uint32{windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE, windows.EVENT_MODIFY_STATE, windows.SYNCHRONIZE}[i]
		if err := windows.DuplicateHandle(windows.CurrentProcess(), h, windows.CurrentProcess(), &out, access, true, 0); err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(out)
		inherited = append(inherited, syscall.Handle(out))
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestPortableApplyConsentGate$", "--",
		strconv.FormatUint(uint64(inherited[0]), 10), strconv.FormatUint(uint64(inherited[1]), 10),
		strconv.FormatUint(uint64(inherited[2]), 10))
	cmd.Env = append(os.Environ(), probe+"=child")
	cmd.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: inherited}
	done := make(chan error, 1)
	go func() { done <- cmd.Run() }()
	if !portableIsSignaled(ready, 5000) {
		t.Fatal("child did not receive inherited handles")
	}
	if err := windows.SetEvent(proceed); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("consent child did not exit")
	}
}

func TestDownloadPortableUpdatePackageExactSize(t *testing.T) {
	payload := []byte("portable fixture payload")
	hash := sha256.Sum256(payload)
	for _, tc := range []struct {
		name    string
		size    int64
		chunked bool
		want    bool
	}{
		{"equal", int64(len(payload)), false, true},
		{"above", int64(len(payload)) - 1, false, false},
		{"below", int64(len(payload)) + 1, false, false},
		{"above_chunked", int64(len(payload)) - 1, true, false},
		{"below_chunked", int64(len(payload)) + 1, true, false},
		{"equal_chunked", int64(len(payload)), true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.chunked {
					w.(http.Flusher).Flush()
				}
				w.Write(payload)
			}))
			defer server.Close()
			path := filepath.Join(t.TempDir(), "fixture.zip")
			progressMu.Lock()
			prior := currentProgress
			progressMu.Unlock()
			t.Cleanup(func() {
				progressMu.Lock()
				currentProgress = prior
				progressMu.Unlock()
			})
			err := downloadUpdatePackageOnce(server.Client(), UpdateInfo{
				Portable: true, DownloadURL: server.URL, AssetSize: tc.size, AssetDigest: hex.EncodeToString(hash[:]),
			}, path)
			if (err == nil) != tc.want {
				t.Fatalf("unexpected error: %v", err)
			}
			if _, err := os.Stat(path); (err == nil) != tc.want {
				t.Fatalf("unexpected stored file state: %v", err)
			}
			if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
				t.Fatalf("transient download not cleaned: %v", err)
			}
		})
	}
}

func TestPortableRollbackCleanupPreservesOtherFiles(t *testing.T) {
	for _, kind := range []string{"empty-after-cleanup", "backup-and-other-file", "wrong-helper", "wrong-directory", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "MyPortable.exe")
			dir := filepath.Join(root, portableUpdatePrefix+"0123456789abcdef0123456789abcdef")
			if kind == "wrong-directory" {
				dir = filepath.Join(root, "other-update")
			}
			data := filepath.Join(root, "Data", "settings.json")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Dir(data), 0700); err != nil {
				t.Fatal(err)
			}
			put := func(path, contents string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			want := func(path, contents string) {
				t.Helper()
				b, err := os.ReadFile(path)
				if err != nil || string(b) != contents {
					t.Fatalf("%s: got %q, %v", path, b, err)
				}
			}
			put(target, "old-app")
			put(data, "user-data")
			helper := filepath.Join(dir, portableHelperName)
			put(helper, "old-app")
			switch kind {
			case "backup-and-other-file":
				put(filepath.Join(dir, portableBackupName), "old-backup")
				put(filepath.Join(dir, "notes.txt"), "user-note")
			case "wrong-helper":
				put(helper, "other-file")
			case "hardlink":
				if err := os.Link(helper, filepath.Join(root, "kept.exe")); err != nil {
					if errors.Is(err, os.ErrPermission) {
						t.Skipf("hardlink creation unavailable here: %v", err)
					}
					t.Fatal(err)
				}
			}
			done, err := windows.CreateEvent(nil, 1, 1, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(done)
			image, err := os.Open(helper)
			if err != nil {
				t.Fatal(err)
			}
			got := cleanupRestoredPortableHelper(target, image, done) == nil
			if got != (kind == "empty-after-cleanup" || kind == "backup-and-other-file") {
				t.Fatalf("cleanup = %v", got)
			}
			want(target, "old-app")
			want(data, "user-data")
			if !got {
				if kind == "wrong-helper" {
					want(helper, "other-file")
				} else {
					want(helper, "old-app")
				}
				return
			}
			if _, err := os.Stat(helper); !os.IsNotExist(err) {
				t.Fatalf("temporary helper still present: %v", err)
			}
			if kind == "empty-after-cleanup" {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("empty stage directory still present: %v", err)
				}
			} else {
				want(filepath.Join(dir, portableBackupName), "old-backup")
				want(filepath.Join(dir, "notes.txt"), "user-note")
			}
		})
	}
}

// The rollback helper can exit before the restored application reaches startup.
func TestPortableRollbackCanIdentifyExitedProcessHandle(t *testing.T) {
	const probe = "CHZZK_ROLLBACK_HANDLE_TEST"
	if os.Getenv(probe) == "1" {
		var b [1]byte
		_, _ = os.Stdin.Read(b[:])
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPortableRollbackCanIdentifyExitedProcessHandle$")
	cmd.Env = append(os.Environ(), probe+"=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		input.Close()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	defer func() {
		input.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	}()
	image, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	defer image.Close()
	fh := windows.Handle(image.Fd())
	want, err := image.Stat()
	if err != nil {
		t.Fatal(err)
	}
	checkImage := func(state string) {
		t.Helper()
		path, err := rollbackHelperImage(h, fh)
		if err != nil {
			t.Fatalf("%s parent image: %v", state, err)
		}
		got, err := os.Stat(path)
		if err != nil || !os.SameFile(want, got) {
			t.Fatalf("%s parent image %q is not the running test binary: %v", state, path, err)
		}
	}
	checkImage("live")
	t.Run("short-path-alias", func(t *testing.T) {
		var buf [32768]uint16
		n, err := windows.GetShortPathName(core.WindowsExtendedPath(os.Args[0]), &buf[0], uint32(len(buf)))
		if err != nil || n == 0 || n >= uint32(len(buf)) {
			t.Fatalf("GetShortPathName: %d, %v", n, err)
		}
		short := windows.UTF16ToString(buf[:n])
		long, err := rollbackHelperImage(h, fh)
		if err != nil {
			t.Fatal(err)
		}
		if strings.EqualFold(short, long) {
			t.Skip("no distinct 8.3 alias on this volume")
		}
		if !portableImageMatchesHandle(short, fh) {
			t.Fatalf("8.3 alias %q rejected for %q", short, long)
		}
	})
	t.Run("different-file-same-contents", func(t *testing.T) {
		clone := filepath.Join(t.TempDir(), "copy.exe")
		data, err := os.ReadFile(os.Args[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(clone, data, 0600); err != nil {
			t.Fatal(err)
		}
		other, err := os.Open(clone)
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		if _, err := rollbackHelperImage(h, windows.Handle(other.Fd())); err == nil {
			t.Fatal("live parent matched a separate copy of its image")
		}
	})
	input.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	checkImage("exited")
}

func TestPortableRejectsInstalledUpdateOffer(t *testing.T) {
	restore := core.SetPortableForTest(t.TempDir())
	defer restore()
	if err := ExecuteUpdate(UpdateInfo{Channel: core.UpdateChannelStable, LatestVersion: "v1.0.1"}, nil); err == nil {
		t.Fatal("portable accepted an installed-edition offer")
	}
}
