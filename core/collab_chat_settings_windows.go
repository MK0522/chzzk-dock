package core

import (
	"io"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows FILE_BASIC_INFO includes ChangeTime (metadata and in-place writes),
// which is not exposed by os.FileInfo. Reading by handle also distinguishes
// atomic replacements which preserve the old length and LastWriteTime.
type collabFileBasicInfo struct {
	creation, access, write, change int64
	attributes, padding             uint32
}

type collabSettingsStamp struct {
	info   os.FileInfo
	change int64
}

func collabFileStamp(f *os.File) (collabSettingsStamp, bool) {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return collabSettingsStamp{}, false
	}
	var basic collabFileBasicInfo
	if err := windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileBasicInfo,
		(*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil || basic.change == 0 {
		return collabSettingsStamp{}, false
	}
	return collabSettingsStamp{info, basic.change}, true
}

func (a collabSettingsStamp) equal(b collabSettingsStamp) bool {
	return a.info != nil && b.info != nil && a.change == b.change &&
		a.info.Size() == b.info.Size() && a.info.ModTime().Equal(b.info.ModTime()) &&
		os.SameFile(a.info, b.info)
}

// CollabSettingsSnapshotCache is owned by the HTTP handlers' settings mutex.
// Returned snapshots are immutable. Never cache failed opens/decodes; unusual
// filesystems without stable change information fall back to a fresh read.
type CollabSettingsSnapshotCache struct {
	path  string
	stamp collabSettingsStamp
	until time.Time
	value *CollabSettings
}

var collabDefaultSnapshot = DefaultCollabSettings()

func (c *CollabSettingsSnapshotCache) Load(path string) *CollabSettings {
	f, err := os.Open(path)
	if err != nil {
		*c = CollabSettingsSnapshotCache{}
		return &collabDefaultSnapshot
	}
	defer f.Close()
	stamp, known := collabFileStamp(f)
	now := time.Now()
	if known && c.path == path && now.Before(c.until) && c.value != nil && c.stamp.equal(stamp) {
		return c.value
	}
	value, ok := DecodeCollabSettings(io.LimitReader(f, CollabSettingsMaxBytes))
	if !ok {
		value = DefaultCollabSettings()
	}
	*c = CollabSettingsSnapshotCache{}
	if known && ok {
		if end, valid := collabFileStamp(f); valid && stamp.equal(end) {
			*c = CollabSettingsSnapshotCache{path, end, now.Add(30 * time.Second), &value}
		}
	}
	return &value
}
