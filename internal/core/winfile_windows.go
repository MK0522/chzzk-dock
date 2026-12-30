//go:build windows

package core

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// WindowsExtendedPath returns a UTF-16 pointer for the given path, or nil on error.
func WindowsExtendedPath(path string) *uint16 {
	p, _ := windows.UTF16PtrFromString(path)
	return p
}

var (
	ErrInvalidLocalPath = errors.New("invalid local path")
	ErrNonLocalDrive    = errors.New("non-local drive")
	ErrReparsePath      = errors.New("reparse path")
)

// isCloudReparsePoint returns true for Windows cloud sync folders (e.g., OneDrive) while rejecting symlinks/junctions.
func isCloudReparsePoint(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	var fd windows.Win32finddata
	h, err := windows.FindFirstFile(p, &fd)
	if err != nil {
		return false
	}
	_ = windows.FindClose(h)
	// Microsoft winnt.h: IO_REPARSE_TAG_CLOUD (0x9000001A) .. IO_REPARSE_TAG_CLOUD_F (0x9000F01A)
	return (fd.Reserved0 & 0xFFFF0FFF) == 0x9000001A
}

// CheckLocalWindowsPath validates that path is an absolute local-volume path with no junctions or symlinks.
// Cloud sync reparse points (such as OneDrive folders) are allowed.
func CheckLocalWindowsPath(path string) error {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || filepath.Clean(path) != path || strings.ContainsAny(path[2:], ":\r\n\"") {
		return ErrInvalidLocalPath
	}
	root, err := windows.UTF16PtrFromString(path[:3])
	if err != nil {
		return ErrInvalidLocalPath
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE:
	default:
		return ErrNonLocalDrive
	}
	dir := path[:3]
	for _, part := range strings.Split(path[3:], "\\") {
		dir = filepath.Join(dir, part)
		p, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			return ErrInvalidLocalPath
		}
		attrs, err := windows.GetFileAttributes(p)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && !isCloudReparsePoint(dir) {
			return ErrReparsePath
		}
	}
	return nil
}

// LocalWindowsPath returns true only for absolute local-volume paths with no junctions or symlinks.
func LocalWindowsPath(path string) bool {
	return CheckLocalWindowsPath(path) == nil
}

// LockFilePath pins a file or directory (and every parent) against reparse-point swaps.
func LockFilePath(target string, directory bool) (string, func(), error) {
	var handles []windows.Handle
	closeAll := func() {
		for _, h := range handles {
			windows.CloseHandle(h)
		}
	}
	if err := CheckLocalWindowsPath(target); err != nil {
		return "", closeAll, err
	}
	var canonical string
	for path := target; ; path = filepath.Dir(path) {
		access := uint32(windows.FILE_READ_ATTRIBUTES)
		share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE)
		flags := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS | windows.FILE_FLAG_OPEN_REPARSE_POINT)
		if path == target {
			access = windows.GENERIC_READ
			if !directory {
				share = windows.FILE_SHARE_READ
			}
		}
		h, err := windows.CreateFile(WindowsExtendedPath(path), access, share, nil, windows.OPEN_EXISTING, flags, 0)
		if err != nil {
			closeAll()
			return "", func() {}, err
		}
		handles = append(handles, h)
		var info windows.ByHandleFileInformation
		if windows.GetFileInformationByHandle(h, &info) != nil || (info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && !isCloudReparsePoint(path)) {
			closeAll()
			return "", func() {}, ErrReparsePath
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
				// TEMP may contain an 8.3 alias. Expand names without following links.
				n, err := windows.GetLongPathName(WindowsExtendedPath(target), &buf[0], uint32(len(buf)))
				if err != nil || n == 0 || n >= uint32(len(buf)) || !strings.EqualFold(canonical, windows.UTF16ToString(buf[:n])) {
					closeAll()
					return "", func() {}, errors.New("installer path changed")
				}
			}
		}
		if path == filepath.Dir(path) {
			break
		}
	}
	return canonical, closeAll, nil
}

// DiscardLockedFile marks an open file/directory handle for deletion on close.
func DiscardLockedFile(h windows.Handle) error {
	remove := byte(1)
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove, 1)
}

// WalkPEResourceDir finds an entry matching wantID (0 = first) in a PE resource directory table.
func WalkPEResourceDir(rsrc []byte, off int, wantID uint32, wantSubdir bool) (int, bool) {
	if off < 0 || off+16 > len(rsrc) {
		return 0, false
	}
	named := int(binary.LittleEndian.Uint16(rsrc[off+12 : off+14]))
	idCount := int(binary.LittleEndian.Uint16(rsrc[off+14 : off+16]))
	start, count := off+16, named+idCount
	if wantID != 0 {
		start, count = off+16+named*8, idCount
	}
	for i := 0; i < count; i++ {
		pos := start + i*8
		if pos+8 > len(rsrc) {
			return 0, false
		}
		id := binary.LittleEndian.Uint32(rsrc[pos : pos+4])
		target := binary.LittleEndian.Uint32(rsrc[pos+4 : pos+8])
		if (wantID == 0 || id == wantID) && (target&0x80000000 != 0) == wantSubdir {
			return int(target & 0x7fffffff), true
		}
	}
	return 0, false
}

// ParsePEVersionStrings extracts StringFileInfo key/value entries from a VS_VERSIONINFO resource buffer.
func ParsePEVersionStrings(buf []byte) map[string]string {
	out := make(map[string]string)
	var walk func(b []byte, inStringTable bool)
	walk = func(b []byte, inStringTable bool) {
		if len(b) < 6 {
			return
		}
		wLength := int(binary.LittleEndian.Uint16(b[0:2]))
		wValueLength := int(binary.LittleEndian.Uint16(b[2:4]))
		wType := binary.LittleEndian.Uint16(b[4:6])
		if wLength < 6 || wLength > len(b) {
			return
		}
		block := b[:wLength]
		key, pos := readUTF16Z(block, 6)
		pos = (pos + 3) &^ 3
		if inStringTable && wType == 1 {
			valBytes := wValueLength * 2
			if pos+valBytes <= len(block) {
				val, _ := readUTF16Z(block[pos:pos+valBytes], 0)
				out[key] = val
			}
			return
		}
		if wType == 0 {
			pos += wValueLength
		} else {
			pos += wValueLength * 2
		}
		pos = (pos + 3) &^ 3
		childInTable := inStringTable
		if key == "StringFileInfo" {
			childInTable = false
		} else if len(key) == 8 {
			if _, err := strconv.ParseUint(key, 16, 32); err == nil {
				childInTable = true
			}
		}
		for pos+6 <= len(block) {
			childLen := int(binary.LittleEndian.Uint16(block[pos : pos+2]))
			if childLen < 6 || pos+childLen > len(block) {
				break
			}
			walk(block[pos:pos+childLen], childInTable)
			pos = (pos + childLen + 3) &^ 3
		}
	}
	walk(buf, false)
	return out
}

func readUTF16Z(b []byte, start int) (string, int) {
	var u16 []uint16
	for i := start; i+2 <= len(b); i += 2 {
		c := binary.LittleEndian.Uint16(b[i : i+2])
		if c == 0 {
			return string(utf16.Decode(u16)), i + 2
		}
		u16 = append(u16, c)
	}
	return string(utf16.Decode(u16)), len(b)
}
