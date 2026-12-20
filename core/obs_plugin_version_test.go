//go:build windows

package core

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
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

	got := parsePEVersionStrings(root)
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
	if fg := parsePEVersionStrings(foreignRoot); fg["ProductName"] == obsProductName {
		t.Fatalf("foreign ProductName unexpectedly matched %q", obsProductName)
	}
}

func TestIsUpgradableOBSModuleBytesRejectsNonPE(t *testing.T) {
	if isUpgradableOBSModuleBytes([]byte("not a dll")) {
		t.Fatal("non-PE bytes must not be treated as upgradable")
	}
}
