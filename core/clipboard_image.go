package core

import (
	"encoding/binary"
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

const cfDIB = 8

var (
	procGetClipboardData         = user32.NewProc("GetClipboardData")
	procIsClipboardFormatAvail   = user32.NewProc("IsClipboardFormatAvailable")
	procRegisterClipboardFormatW = user32.NewProc("RegisterClipboardFormatW")
	procGlobalSize               = kernel32.NewProc("GlobalSize")
)

// GetClipboardImageBytes: Windows 클립보드에서 PNG 또는 CF_DIB 이미지를 읽어 이미지 바이트와 MIME 타입을 반환합니다.
func GetClipboardImageBytes() ([]byte, string, error) {
	pngName, _ := syscall.UTF16PtrFromString("PNG")
	cfPNG, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(pngName)))

	hasPNG := false
	if cfPNG != 0 {
		r, _, _ := procIsClipboardFormatAvail.Call(cfPNG)
		hasPNG = r != 0
	}
	rDIB, _, _ := procIsClipboardFormatAvail.Call(cfDIB)
	hasDIB := rDIB != 0

	if !hasPNG && !hasDIB {
		return nil, "", fmt.Errorf("no image in clipboard")
	}

	var opened bool
	for i := 0; i < 10; i++ {
		r, _, _ := procOpenClipboard.Call(0)
		if r != 0 {
			opened = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !opened {
		return nil, "", fmt.Errorf("OpenClipboard failed")
	}
	defer procCloseClipboard.Call()

	if hasPNG {
		if raw, err := readClipboardGlobalBytes(cfPNG); err == nil && len(raw) > 8 {
			return raw, "image/png", nil
		}
	}
	if hasDIB {
		dib, err := readClipboardGlobalBytes(cfDIB)
		if err != nil {
			return nil, "", err
		}
		bmp, err := wrapDIBAsBMP(dib)
		if err != nil {
			return nil, "", err
		}
		return bmp, "image/bmp", nil
	}
	return nil, "", fmt.Errorf("no readable image in clipboard")
}

func readClipboardGlobalBytes(format uintptr) ([]byte, error) {
	hMem, _, err := procGetClipboardData.Call(format)
	if hMem == 0 {
		return nil, fmt.Errorf("GetClipboardData failed: %v", err)
	}
	sz, _, _ := procGlobalSize.Call(hMem)
	if sz == 0 {
		return nil, fmt.Errorf("GlobalSize returned 0")
	}
	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return nil, fmt.Errorf("GlobalLock failed: %v", err)
	}
	defer procGlobalUnlock.Call(hMem)

	src := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(sz))
	out := make([]byte, len(src))
	copy(out, src)
	return out, nil
}

func wrapDIBAsBMP(dib []byte) ([]byte, error) {
	if len(dib) < 40 {
		return nil, fmt.Errorf("invalid DIB header")
	}
	biSize := binary.LittleEndian.Uint32(dib[0:4])
	if biSize < 12 || int(biSize) > len(dib) {
		return nil, fmt.Errorf("invalid DIB header size")
	}
	var biBitCount uint16
	var biCompression, biClrUsed uint32
	if biSize >= 40 {
		biBitCount = binary.LittleEndian.Uint16(dib[14:16])
		biCompression = binary.LittleEndian.Uint32(dib[16:20])
		biClrUsed = binary.LittleEndian.Uint32(dib[32:36])
	}
	colorCount := biClrUsed
	if colorCount == 0 && biBitCount > 0 && biBitCount <= 8 {
		colorCount = 1 << biBitCount
	}
	var masksSize uint32
	if biSize == 40 && biCompression == 3 {
		masksSize = 12
	}
	pixelOffset := 14 + biSize + masksSize + colorCount*4
	totalSize := uint32(14 + len(dib))

	bmp := make([]byte, totalSize)
	bmp[0] = 'B'
	bmp[1] = 'M'
	binary.LittleEndian.PutUint32(bmp[2:6], totalSize)
	binary.LittleEndian.PutUint32(bmp[10:14], pixelOffset)
	copy(bmp[14:], dib)
	return bmp, nil
}
