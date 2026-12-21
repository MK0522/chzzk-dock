package core

import (
	"context"
	"errors"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func mockRegisteredRoute(bool) (updateRoute, error) {
	p, e := os.Executable()
	return updateRoute{target: p}, e
}

func TestUpdateOfferRequiresUsableInstaller(t *testing.T) {
	info := UpdateInfo{HasUpdate: true, ShouldPrompt: true, DownloadURL: "https://example.invalid/setup", AssetDigest: strings.Repeat("a", 64)}
	moved := func(capable bool) (updateRoute, error) {
		if !capable {
			return updateRoute{}, errReplaceUnavailable
		}
		return updateRoute{replace: true}, nil
	}
	if got := availableUpdate(info, moved); got.HasUpdate || got.ShouldPrompt || got.UnavailableReason != errReplaceUnavailable.Error() {
		t.Fatalf("unsupported replacement offered: %+v", got)
	}
	if got := availableUpdate(info, mockRegisteredRoute); !got.HasUpdate || !got.ShouldPrompt {
		t.Fatalf("registered installation blocked: %+v", got)
	}
	info.replaceCapable = true
	if got := availableUpdate(info, moved); !got.HasUpdate || !got.ShouldPrompt {
		t.Fatalf("supported replacement blocked: %+v", got)
	}
	info.AssetDigest = ""
	if got := availableUpdate(info, mockRegisteredRoute); got.HasUpdate || got.ShouldPrompt || got.UnavailableReason == "" {
		t.Fatalf("unverified installer offered: %+v", got)
	}
}

func TestSetupCapabilityGate(t *testing.T) {
	sha := "sha256:" + strings.Repeat("a", 64)
	a := setupAsset{setupAssetName, replaceAssetLabel, 5, sha, "https://github.com/MK0522/chzzk-dock/releases/download/v1.0.0/" + setupAssetName}
	if !a.supportsReplacement("v1.0.0") {
		t.Fatal("exact release should be accepted")
	}
	cases := []func(*setupAsset){func(x *setupAsset) { x.Label = "" }, func(x *setupAsset) { x.Label = "chzzk-dock-setup.exe (Windows Installer)" }, func(x *setupAsset) { x.Name = "other-setup.exe" }, func(x *setupAsset) { x.Size = 0 }, func(x *setupAsset) { x.Digest = "sha256:" + strings.Repeat("g", 64) }, func(x *setupAsset) { x.URL += "?redirect=1" }, func(x *setupAsset) { x.URL = strings.Replace(x.URL, "v1.0.0", "v1.0.1", 1) }}
	for _, mutate := range cases {
		x := a
		mutate(&x)
		if x.supportsReplacement("v1.0.0") {
			t.Fatalf("bad capability: %+v", x)
		}
	}
	if _, ok := selectSetupAsset([]setupAsset{a, a}); ok {
		t.Fatal("duplicate asset")
	}
	if _, ok := selectSetupAsset([]setupAsset{{Name: "chzzk-dock-setup-old.exe"}}); ok {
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
	views := func(_ registry.Key, v uint32) (string, bool, error) {
		if v == registry.WOW64_32KEY {
			return dir, true, nil
		}
		return filepath.Join(dir, "other"), true, nil
	}
	for _, c := range []struct {
		name, path                       string
		lookup                           installLookup
		capable, elevated, replace, fail bool
	}{
		{"registered legacy", target, lookup, false, false, false, false}, {"ordinary", target, lookup, true, false, false, false},
		{"moved", moved, lookup, true, false, true, false}, {"no record", moved, noReg, true, false, true, false},
		{"legacy moved", moved, lookup, false, false, false, true}, {"elevated copy", moved, lookup, true, true, false, true},
		{"unknown", moved, denied, true, false, false, true}, {"duplicate scopes", target, multiple, true, false, false, true},
		{"ambiguous views", target, views, true, false, false, true}, {"machine install", target, machine, true, false, false, false}, {"relative", "bad.exe", noReg, true, false, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, e := selectUpdateRoute(c.path, c.lookup, c.capable, c.elevated)
			if (e != nil) != c.fail || r.replace != c.replace || e == nil && r.target != c.path {
				t.Fatalf("route=%+v err=%v", r, e)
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
	if err := SaveSettings(AppSettings{UpdateChannel: UpdateChannelRC}); err != nil {
		t.Fatal(err)
	}
	info := UpdateInfo{Channel: UpdateChannelRC, LatestVersion: "v1.2.3"}
	calls := 0
	start := func() error { calls++; return nil }
	if err := info.withCurrentChannel(start); err != nil || calls != 1 {
		t.Fatal("current approval was rejected", err)
	}
	// Simulate an independent writer without updating this process's cache.
	for _, data := range []string{`{"update_channel":"stable"}`, "broken"} {
		if err := os.WriteFile(getSettingsFilePath(), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := info.withCurrentChannel(start); err == nil || calls != 1 {
			t.Fatal("installer started without a matching saved channel", err)
		}
	}
}

func TestReplacementProceedGate(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	info := UpdateInfo{Channel: UpdateChannelStable, LatestVersion: "v1.2.3"}
	t.Run("channel changed while setup was preparing", func(t *testing.T) {
		ready, child, proceed := setupEvent(t, nil), setupEvent(t, nil), setupEvent(t, nil)
		if windows.SetEvent(ready) != nil {
			t.Fatal("Ready")
		}
		stale := UpdateInfo{Channel: UpdateChannelRC, LatestVersion: "v1.2.3"}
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
		info := UpdateInfo{Channel: UpdateChannelStable, LatestVersion: "v1.2.3", replaceCapable: true}
		route := func(bool) (updateRoute, error) { return updateRoute{replace: true}, nil }
		if err := executeUpdate(info, nil, route); !errors.Is(err, errReplaceNoShutdown) {
			t.Fatal(err)
		}
	})
}

func TestUpdateHealthyHandshake(t *testing.T) {
	const n = "f0de485fd0824dceab387af65cbbcc02"
	h := setupEvent(t, windowsPath(`Local\ChzzkReplaceHealthy-`+n))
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

func TestReplaceVersionNormalization(t *testing.T) {
	for text, want := range map[string]string{"v1.2.3": "1.2.3", "1.2.3": "1.2.3", "v1.2.3-alpha2": "1.2.3-alpha2", "v1.2.3-beta10": "1.2.3-beta10", "v1.2.3-rc1": "1.2.3-rc1", "vv1.2.3": "", "V1.2.3": "", "v1.2.3-beta.1": "", "v1.2.3-rc": "", "v1.2.3+metadata": "", "v1.2.3-α1": "", "1.2.3 ": "", "v" + strings.Repeat("1", 64) + ".2.3": ""} {
		if got := normalizeReplaceTag(text); got != want {
			t.Errorf("normalize(%q)=%q want %q", text, got, want)
		}
	}
}
func TestUpdaterRefusesUncertainBeforeShutdown(t *testing.T) {
	stopped := false
	e := executeUpdate(UpdateInfo{Channel: UpdateChannelStable, LatestVersion: "v1.2.3"}, func() { stopped = true }, func(bool) (updateRoute, error) { return updateRoute{}, errUpdateLocation })
	if !errors.Is(e, errUpdateLocation) || stopped {
		t.Fatal(e, stopped)
	}
}
