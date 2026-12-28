//go:build windows

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func saveDiagnosticLogAs(hwnd uintptr, text string) (bool, error) {
	dir := GetLogDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return false, err
	}
	path, err := pickDiagnosticLogPath(hwnd, dir, "chzzk-dock-"+time.Now().Format("20060102-150405")+".log")
	if err != nil || path == "" {
		return false, err
	}
	if isManagedDiagnosticLog(dir, path) {
		return false, fmt.Errorf("자동 기록 파일에 덮어쓸 수 없습니다")
	}
	if err := writeNewDiagnosticLog(path, text); err != nil {
		return false, err
	}
	return true, nil
}

func writeNewDiagnosticLog(path, text string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(text)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func isManagedDiagnosticLog(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	rel = strings.ToLower(rel)
	if rel == activeSessionFile || rel == filepath.Join("remote", "remote.log") || rel == filepath.Join("remote", "remote-previous.log") {
		return true
	}
	return filepath.Base(rel) == rel && strings.HasSuffix(rel, ".log") &&
		(strings.HasPrefix(rel, "error-") || strings.HasPrefix(rel, "crash-"))
}

func pickDiagnosticLogPath(hwnd uintptr, dir, name string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hrInit, _, _ := procCoInitializeEx.Call(0, 2 /* COINIT_APARTMENTTHREADED */)
	if int32(hrInit) < 0 {
		return "", fmt.Errorf("저장 대화상자 초기화 실패 (0x%08X)", uint32(hrInit))
	}
	defer procCoUninitialize.Call()

	clsidFileSaveDialog := winGUID{0xC0B4E2F3, 0xBA21, 0x4773, [8]byte{0x8D, 0xBA, 0x33, 0x5E, 0xC9, 0x46, 0xEB, 0x8B}}
	iidIFileSaveDialog := winGUID{0x84BCCD23, 0x5FDE, 0x4CDB, [8]byte{0xAE, 0xA4, 0xAF, 0x64, 0xB8, 0x3D, 0x78, 0xAB}}
	iidIShellItem := winGUID{0x43826D1E, 0xE718, 0x42EE, [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}

	var dialog **[27]uintptr
	var folder, selected **[8]uintptr
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileSaveDialog)), 0, 1,
		uintptr(unsafe.Pointer(&iidIFileSaveDialog)), uintptr(unsafe.Pointer(&dialog)))
	if int32(hr) < 0 || dialog == nil {
		return "", fmt.Errorf("저장 대화상자 생성 실패 (0x%08X)", uint32(hr))
	}
	methods := *dialog
	defer syscall.SyscallN(methods[2], uintptr(unsafe.Pointer(dialog))) // IUnknown::Release

	dirPtr, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return "", err
	}
	hr, _, _ = procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(dirPtr)), 0,
		uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&folder)))
	if int32(hr) < 0 || folder == nil {
		return "", fmt.Errorf("로그 폴더 열기 실패 (0x%08X)", uint32(hr))
	}
	folderMethods := *folder
	defer syscall.SyscallN(folderMethods[2], uintptr(unsafe.Pointer(folder)))

	const options = 0x8 | 0x40 | 0x800 | 0x02000000 // NoChangeDir, ForceFileSystem, PathMustExist, DontAddToRecent
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	titlePtr, _ := syscall.UTF16PtrFromString("진단 로그 저장 (새 파일)")
	extPtr, _ := syscall.UTF16PtrFromString("log")
	if result, _, _ := syscall.SyscallN(methods[9], uintptr(unsafe.Pointer(dialog)), options); int32(result) < 0 { // SetOptions
		return "", fmt.Errorf("저장 대화상자 옵션 설정 실패 (0x%08X)", uint32(result))
	}
	if result, _, _ := syscall.SyscallN(methods[12], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(folder))); int32(result) < 0 { // SetFolder
		return "", fmt.Errorf("저장 시작 폴더 설정 실패 (0x%08X)", uint32(result))
	}
	// syscall 호출 시 포인터를 직접 전달하여 UTF-16 문자열의 수명을 유지한다.
	_, _, _ = syscall.SyscallN(methods[15], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(namePtr)))  // SetFileName
	_, _, _ = syscall.SyscallN(methods[17], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(titlePtr))) // SetTitle
	_, _, _ = syscall.SyscallN(methods[22], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(extPtr)))   // SetDefaultExtension
	hr, _, _ = syscall.SyscallN(methods[3], uintptr(unsafe.Pointer(dialog)), hwnd)                              // Show
	if uint32(hr) == 0x800704C7 {                                                                               // ERROR_CANCELLED
		return "", nil
	}
	if int32(hr) < 0 {
		return "", fmt.Errorf("저장 대화상자 표시 실패 (0x%08X)", uint32(hr))
	}
	hr, _, _ = syscall.SyscallN(methods[20], uintptr(unsafe.Pointer(dialog)), uintptr(unsafe.Pointer(&selected))) // GetResult
	if int32(hr) < 0 || selected == nil {
		return "", fmt.Errorf("선택한 경로 읽기 실패 (0x%08X)", uint32(hr))
	}
	selectedMethods := *selected
	defer syscall.SyscallN(selectedMethods[2], uintptr(unsafe.Pointer(selected)))
	var path *uint16
	hr, _, _ = syscall.SyscallN(selectedMethods[5], uintptr(unsafe.Pointer(selected)), 0x80058000, uintptr(unsafe.Pointer(&path))) // SIGDN_FILESYSPATH
	if result, ok := takeCOMString(hr, path); ok && result != "" {
		return result, nil
	}
	return "", fmt.Errorf("선택한 경로를 읽을 수 없습니다")
}
