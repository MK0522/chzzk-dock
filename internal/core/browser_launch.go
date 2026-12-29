//go:build windows

package core

import (
	"net/url"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	shlwapiDLL            = syscall.NewLazyDLL("shlwapi.dll")
	procAssocQueryStringW = shlwapiDLL.NewProc("AssocQueryStringW")
)

const (
	ASSOCSTR_EXECUTABLE = 2
	ASSOCSTR_PROGID     = 20
)

// GetDefaultBrowserName: Windows 공식 Shell API(AssocQueryStringW)를 통해 기본 웹 브라우저 이름을 감지합니다.
func GetDefaultBrowserName() string {
	assocPtr, _ := syscall.UTF16PtrFromString("https")
	extraPtr, _ := syscall.UTF16PtrFromString("open")

	buf := make([]uint16, 512)
	cch := uint32(len(buf))

	// 1차: ASSOCSTR_EXECUTABLE (2)
	ret, _, _ := procAssocQueryStringW.Call(
		0,
		uintptr(ASSOCSTR_EXECUTABLE),
		uintptr(unsafe.Pointer(assocPtr)),
		uintptr(unsafe.Pointer(extraPtr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&cch)),
	)

	var detected string
	if ret == 0 && cch > 0 && int(cch) <= len(buf) {
		detected = syscall.UTF16ToString(buf[:cch])
	}

	// 2차: 실패 시 ASSOCSTR_PROGID (20) 조회
	if detected == "" {
		cch = uint32(len(buf))
		ret, _, _ = procAssocQueryStringW.Call(
			0,
			uintptr(ASSOCSTR_PROGID),
			uintptr(unsafe.Pointer(assocPtr)),
			uintptr(unsafe.Pointer(extraPtr)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&cch)),
		)
		if ret == 0 && cch > 0 && int(cch) <= len(buf) {
			detected = syscall.UTF16ToString(buf[:cch])
		}
	}

	if detected == "" {
		return "기본 브라우저"
	}

	p := strings.ToLower(detected)
	switch {
	case strings.Contains(p, "whale"):
		return "네이버 웨일(Whale)"
	case strings.Contains(p, "chrome"):
		return "구글 크롬(Chrome)"
	case strings.Contains(p, "msedge") || strings.Contains(p, "edge"):
		return "마이크로소프트 엣지(Edge)"
	case strings.Contains(p, "firefox"):
		return "파이어폭스(Firefox)"
	case strings.Contains(p, "brave"):
		return "브레이브(Brave)"
	case strings.Contains(p, "opera"):
		return "오페라(Opera)"
	default:
		base := filepath.Base(detected)
		if base != "" && base != "." {
			return strings.TrimSuffix(base, filepath.Ext(base))
		}
		return detected
	}
}

// ValidateExternalHTTPURL: 외부 브라우저 실행 대상 URL이 안전한 http(s) URL인지 검증합니다.
func ValidateExternalHTTPURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	return u.String(), true
}

// OpenBrowser: Win32 ShellExecuteW를 통해 기본 웹 브라우저로 대상 URL을 엽니다.
func OpenBrowser(targetURL string) {
	safeURL, ok := ValidateExternalHTTPURL(targetURL)
	if !ok {
		LogWarn("[Security] 허용되지 않은 외부 URL 실행 차단")
		return
	}
	verbPtr, _ := syscall.UTF16PtrFromString("open")
	urlPtr, _ := syscall.UTF16PtrFromString(safeURL)
	procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verbPtr)), uintptr(unsafe.Pointer(urlPtr)), 0, 0, 1 /* SW_SHOWNORMAL */)
}
