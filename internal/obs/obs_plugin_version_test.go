//go:build windows

package obs

import (
	"chzzk-dock/internal/core"
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"

	obsplugin "chzzk-dock/obs-plugin"
)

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

func TestParsePEVersionStrings(t *testing.T) {
	product := buildVersionBlock("ProductName", utf16ZBytes(obsProductName), 1)
	internal := buildVersionBlock("InternalName", utf16ZBytes(obsInternalFileName), 1)
	fileVer := buildVersionBlock("FileVersion", utf16ZBytes("0.8.2.1"), 1)
	table := buildVersionBlock("041204b0", nil, 1, product, internal, fileVer)
	sfi := buildVersionBlock("StringFileInfo", nil, 1, table)
	root := buildVersionBlock("VS_VERSION_INFO", make([]byte, 52), 0, sfi)

	got := core.ParsePEVersionStrings(root)
	if got["ProductName"] != obsProductName {
		t.Fatalf("ProductName = %q, want %q", got["ProductName"], obsProductName)
	}
	if got["InternalName"] != obsInternalFileName {
		t.Fatalf("InternalName = %q, want %q", got["InternalName"], obsInternalFileName)
	}
	if got["FileVersion"] != "0.8.2.1" {
		t.Fatalf("FileVersion = %q, want 0.8.2.1", got["FileVersion"])
	}

	foreignProduct := buildVersionBlock("ProductName", utf16ZBytes("Other Plugin"), 1)
	foreignTable := buildVersionBlock("040904b0", nil, 1, foreignProduct, internal)
	foreignRoot := buildVersionBlock("VS_VERSION_INFO", make([]byte, 52), 0, buildVersionBlock("StringFileInfo", nil, 1, foreignTable))
	if fg := core.ParsePEVersionStrings(foreignRoot); fg["ProductName"] == obsProductName {
		t.Fatalf("foreign ProductName unexpectedly matched %q", obsProductName)
	}
}

func TestOBSModuleProductVersionRejectsNonPE(t *testing.T) {
	if _, ok := obsModuleProductVersion([]byte("not a dll")); ok {
		t.Fatal("non-PE bytes must not be treated as upgradable")
	}
}

func TestOBSModuleRejectsUnrecognizedVersionResource(t *testing.T) {
	// This non-executable fixture has ProductVersion, but does not identify itself as our DLL.
	dll := fixturePortablePE(t, pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_DLL, "1", "Other plugin")
	if _, ok := obsModuleProductVersion(dll); ok {
		t.Fatal("foreign versioned DLL must not qualify as revision zero")
	}
	f, err := pe.NewFile(bytes.NewReader(dll))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Truncate the data for RT_VERSION without removing its directory entry.
	sec := f.Section(".rsrc")
	binary.LittleEndian.PutUint32(dll[int(sec.Offset)+76:], 0)
	if _, ok := obsModuleProductVersion(dll); ok {
		t.Fatal("malformed version resource must not qualify as revision zero")
	}
}

func TestOBSModuleStateForVersions(t *testing.T) {
	for _, tc := range []struct {
		name, installed, embedded string
		want                      obsModuleState
	}{
		{"same", "1", "1", obsModuleCurrent},
		{"unversioned", "", "1", obsModulePrevious},
		{"explicit-zero-is-not-a-release", "0", "1", obsModuleConflict},
		{"released", "0.8.3-beta2", "1", obsModuleCurrent},
		{"released-to-new", "0.8.3-beta2", "2", obsModulePrevious},
		{"older", "2", "10", obsModulePrevious},
		{"newer", "10", "2", obsModuleCurrent},
		{"invalid", "invalid", "1", obsModuleConflict},
		{"unknown-old-format", "0.9.0", "1", obsModuleConflict},
		{"invalid-embedded", "1", "", obsModuleConflict},
		{"zero-embedded", "1", "0", obsModuleConflict},
		{"bad-embedded", "1", "01", obsModuleConflict},
		{"uint16-max", "1", "65535", obsModulePrevious},
		{"negative", "-1", "1", obsModuleConflict},
		{"signed-decimal", "+1", "1", obsModuleConflict},
		{"outside-windows-version-range", "65536", "1", obsModuleConflict},
		{"overflow-target", "1", "65536", obsModuleConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := obsModuleStateForVersions(tc.installed, tc.embedded); got != tc.want {
				t.Fatalf("state = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOBSPluginUpgradePreservesLauncher(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "new", "chzzk-dock.exe")
	other := filepath.Join(dir, "original", "chzzk-dock.exe")
	for _, tc := range []struct{ name, target string }{
		{"other-app", other}, {"current-app", current}, {"unlinked", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			launcher := filepath.Join(t.TempDir(), "launcher.txt")
			if tc.target != "" {
				if err := os.WriteFile(launcher, []byte(tc.target), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := setOBSAutoStart(launcher, false); err != nil {
				t.Fatal(err)
			}
			before := OBSPluginStatus{launcher: launcher, Executable: current, UpgradeRequired: true}
			before.readLauncherState()
			if before.Linked != (tc.target == current) || (tc.target == other && before.LinkedExecutable != other) || before.AutoStart {
				t.Fatalf("old module hid the existing link: %+v", before)
			}
			after := OBSPluginStatus{launcher: launcher, Executable: current, Installed: true}
			after.readLauncherState()
			if err := after.applyLauncher(OBSPluginRequest{Upgrade: true}); err != nil {
				t.Fatal(err)
			}
			if got := readOBSLauncher(launcher); got != tc.target || obsAutoStart(launcher) {
				t.Fatalf("upgrade changed link or autostart: %q", got)
			}
			if tc.target == "" {
				if _, err := os.Stat(launcher); !os.IsNotExist(err) {
					t.Fatalf("upgrade created a launcher: %v", err)
				}
			}
			if tc.target == other {
				req := OBSPluginRequest{ExpectedLinkedExecutable: &other}
				if !after.matches(req) || after.applyLauncher(req) != nil || readOBSLauncher(launcher) != current {
					t.Fatal("explicit relink did not select the current executable")
				}
			}
			if tc.target == "" {
				if err := after.applyLauncher(OBSPluginRequest{Install: true}); err != nil || readOBSLauncher(launcher) != current {
					t.Fatal("initial install did not link the current executable")
				}
			}
		})
	}
}

func TestOBSModuleSameVersionDifferentBinary(t *testing.T) {
	if len(obsplugin.DLL) == 0 {
		t.Skip("embedded OBS DLL unavailable")
	}
	id, ok := obsModuleProductVersion(obsplugin.DLL)
	if n, valid := obsModuleRevision(id.version); !ok || !valid || n == 0 {
		t.Fatalf("embedded OBS DLL version = %q, recognized = %v", id.version, ok)
	}
	b := append(append([]byte(nil), obsplugin.DLL...), 0)
	path := filepath.Join(t.TempDir(), obsModuleName)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if got := obsModuleAt(path); got != obsModuleCurrent {
		t.Fatalf("same version with different bytes: state = %v, want current", got)
	}
}

// Use a copy in memory only: an empty RT_VERSION root models the legacy metadata
// missing from the shipped pre-beta2 DLLs while keeping the real OBS export layout.
func TestOBSModuleLegacyStaticIdentity(t *testing.T) {
	if len(obsplugin.DLL) == 0 {
		t.Skip("requires the native OBS DLL embedded by the release build")
	}
	b := bytes.Clone(obsplugin.DLL)
	f, err := pe.NewFile(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rsrc := f.Section(".rsrc")
	if rsrc == nil {
		t.Fatal("expected versioned fixture")
	}
	clear(b[rsrc.Offset+12 : rsrc.Offset+16])
	identity, ok := obsModuleProductVersion(b)
	if !ok || !identity.legacy || identity.version != "" {
		t.Fatalf("recognized legacy identity = %+v, ok=%v", identity, ok)
	}
	path := filepath.Join(t.TempDir(), obsModuleName)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if got := obsModuleAt(path); got != obsModuleCompatible {
		t.Fatalf("confirmed unversioned plugin state=%v; want compatible", got)
	}
	// Independently removing any product/launcher marker must disable the legacy path.
	for _, marker := range []string{"obs_module_description\x00", "CHZZK Dock for OBS Studio\x00", "chzzk-dock.main\x00",
		"chzzk-dock.mini\x00", "chzzk-dock.stats\x00", "GET /obs-plugin/ready HTTP/1.1\r\n"} {
		t.Run(marker[:len(marker)-1], func(t *testing.T) {
			altered := bytes.ReplaceAll(b, []byte(marker), bytes.Repeat([]byte{'_'}, len(marker)))
			if _, ok := obsModuleProductVersion(altered); ok {
				t.Fatal("unidentified legacy DLL accepted")
			}
		})
	}
	// Rename only the export directory's declared DLL name, not the disk filename.
	dirRVA := f.OptionalHeader.(*pe.OptionalHeader64).DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_EXPORT].VirtualAddress
	ro := f.Section(".rdata")
	dirOffset := ro.Offset + (dirRVA - ro.VirtualAddress)
	nameRVA := binary.LittleEndian.Uint32(b[dirOffset+12:])
	b[ro.Offset+(nameRVA-ro.VirtualAddress)] = 'X'
	if _, ok := obsModuleProductVersion(b); ok {
		t.Fatal("foreign PE export DLL name accepted")
	}
}

func fixturePortablePE(t *testing.T, machine, characteristics uint16, version, description string) []byte {
	t.Helper()
	product := buildVersionBlock("ProductVersion", utf16ZBytes(version), 1)
	desc := buildVersionBlock("FileDescription", utf16ZBytes(description), 1)
	res := buildVersionBlock("VS_VERSION_INFO", make([]byte, 52), 0, buildVersionBlock("StringFileInfo", nil, 1, buildVersionBlock("041204B0", nil, 1, product, desc)))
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

func TestOBSModuleUnversionedForeignRejected(t *testing.T) {
	dll := fixturePortablePE(t, pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_DLL, "", "Other plugin")
	// This fixture's resource directory starts at file offset 512.
	clear(dll[512+12 : 512+16])
	if _, ok := obsModuleProductVersion(dll); ok {
		t.Fatal("versionless foreign DLL must not qualify as revision zero")
	}
}
