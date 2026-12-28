//go:build windows

package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	advapi32        = syscall.NewLazyDLL("advapi32.dll")
	procCredWriteW  = advapi32.NewProc("CredWriteW")
	procCredReadW   = advapi32.NewProc("CredReadW")
	procCredDeleteW = advapi32.NewProc("CredDeleteW")
	procCredFree    = advapi32.NewProc("CredFree")
)

const (
	CRED_TYPE_GENERIC          = 1
	CRED_PERSIST_LOCAL_MACHINE = 2
	CRED_TARGET_NAME           = "ChzzkObsDock/NaverSession"
)

type FILETIME struct {
	DwLowDateTime  uint32
	DwHighDateTime uint32
}

// CREDENTIALW: Windows advapi32 Credential 구조체 매핑
type CREDENTIALW struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        FILETIME
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

// SessionToken: 순수 네이버 세션 쿠키 자격 증명 모델 (단일 세션)
type SessionToken struct {
	NidAut string `json:"nid_aut"`
	NidSes string `json:"nid_ses"`
}

// Config: 네이버 세션 쿠키 자격 증명 모델 (하위 호환 활성 필드 및 세션 목록 포함)
type Config struct {
	NidAut   string         `json:"nid_aut"`
	NidSes   string         `json:"nid_ses"`
	Sessions []SessionToken `json:"sessions,omitempty"`
}

var (
	credLock         sync.Mutex
	volatileSessions map[string][]SessionToken
	cachedConfig     *Config
	cachedConfigMu   sync.RWMutex
)

// UseInMemorySessions selects process-local credentials for an isolated run.
// Call once at startup, before starting any session readers or workers.
func UseInMemorySessions() {
	credLock.Lock()
	volatileSessions = make(map[string][]SessionToken)
	credLock.Unlock()
	InvalidateConfigCache()
}

// InvalidateConfigCache: 메모리 캐시를 무효화하여 최신 자격 증명을 다시 로드하도록 강제합니다.
func InvalidateConfigCache() {
	cachedConfigMu.Lock()
	cachedConfig = nil
	cachedConfigMu.Unlock()
}

// CredWriteSessions: Windows Credential Manager 시스템 보안 금고에 순수 세션 배열 JSON 직렬화 저장
func CredWriteSessions(targetName string, sessions []SessionToken) bool {
	credLock.Lock()
	defer credLock.Unlock()
	return credWriteSessionsLocked(targetName, sessions)
}

func credWriteSessionsLocked(targetName string, sessions []SessionToken) bool {
	if volatileSessions != nil {
		volatileSessions[targetName] = slices.Clone(sessions)
		return true
	}

	blobBytes, err := json.Marshal(sessions)
	if err != nil {
		return false
	}

	targetNamePtr, err := syscall.UTF16PtrFromString(targetName)
	if err != nil {
		return false
	}

	commentPtr, _ := syscall.UTF16PtrFromString("CHZZK OBS Dock Naver Session Credentials")
	userNamePtr, _ := syscall.UTF16PtrFromString("ChzzkObsDockUser")

	var blobPtr *byte
	if len(blobBytes) > 0 {
		blobPtr = &blobBytes[0]
	}

	cred := CREDENTIALW{
		Flags:              0,
		Type:               CRED_TYPE_GENERIC,
		TargetName:         targetNamePtr,
		Comment:            commentPtr,
		CredentialBlobSize: uint32(len(blobBytes)),
		CredentialBlob:     blobPtr,
		Persist:            CRED_PERSIST_LOCAL_MACHINE,
		UserName:           userNamePtr,
	}

	r1, _, callErr := procCredWriteW.Call(
		uintptr(unsafe.Pointer(&cred)),
		0,
	)
	runtime.KeepAlive(blobBytes)
	runtime.KeepAlive(targetNamePtr)
	runtime.KeepAlive(commentPtr)
	runtime.KeepAlive(userNamePtr)
	runtime.KeepAlive(&cred)
	if r1 == 0 {
		LogError("[Credentials] CredWriteW 실패: %v", callErr)
		return false
	}

	return true
}

// CredReadSessions: Windows Credential Manager에서 세션 목록 로드 (레거시 단일 객체 감지 및 자동 마이그레이션 지원)
func CredReadSessions(targetName string) []SessionToken {
	credLock.Lock()
	defer credLock.Unlock()
	return credReadSessionsLocked(targetName)
}

func credReadSessionsLocked(targetName string) []SessionToken {
	if volatileSessions != nil {
		return slices.Clone(volatileSessions[targetName])
	}

	targetNamePtr, err := syscall.UTF16PtrFromString(targetName)
	if err != nil {
		return nil
	}

	var pCred *CREDENTIALW
	r1, _, _ := procCredReadW.Call(
		uintptr(unsafe.Pointer(targetNamePtr)),
		uintptr(CRED_TYPE_GENERIC),
		0,
		uintptr(unsafe.Pointer(&pCred)),
	)
	runtime.KeepAlive(targetNamePtr)

	if r1 == 0 || pCred == nil {
		return nil
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(pCred)))

	if pCred.CredentialBlobSize == 0 || pCred.CredentialBlob == nil {
		return nil
	}

	rawBytes := unsafe.Slice(pCred.CredentialBlob, pCred.CredentialBlobSize)
	trimmed := strings.TrimSpace(string(rawBytes))
	if len(trimmed) == 0 {
		return nil
	}

	// [과도기 마이그레이션] 시작 기호('{')로 레거시 객체 감지 시 배열로 자동 변환하여 덮어쓰기
	if trimmed[0] == '{' {
		var legacy struct {
			NidAut string `json:"nid_aut"`
			NidSes string `json:"nid_ses"`
		}
		if err := json.Unmarshal([]byte(trimmed), &legacy); err == nil {
			aut := strings.TrimSpace(legacy.NidAut)
			ses := strings.TrimSpace(legacy.NidSes)
			if aut != "" || ses != "" {
				migrated := []SessionToken{{NidAut: aut, NidSes: ses}}
				blobBytes, _ := json.Marshal(migrated)
				var blobPtr *byte
				if len(blobBytes) > 0 {
					blobPtr = &blobBytes[0]
				}
				newCred := *pCred
				newCred.CredentialBlobSize = uint32(len(blobBytes))
				newCred.CredentialBlob = blobPtr
				procCredWriteW.Call(uintptr(unsafe.Pointer(&newCred)), 0)
				runtime.KeepAlive(blobBytes)
				runtime.KeepAlive(&newCred)
				LogInfo("[Credentials] 레거시 단일 세션 감지 -> 신규 세션 배열 스키마로 자동 마이그레이션 완료")
				return migrated
			}
		}
		return nil
	}

	// 신규 배열 규격 파싱 ('[' 로 시작)
	var sessions []SessionToken
	if err := json.Unmarshal([]byte(trimmed), &sessions); err != nil {
		return nil
	}
	return sessions
}

// CredDelete: Windows Credential Manager 시스템 보안 금고에서 대상 자격 증명 삭제
func CredDelete(targetName string) bool {
	credLock.Lock()
	defer credLock.Unlock()
	return credDeleteLocked(targetName)
}

func credDeleteLocked(targetName string) bool {
	if volatileSessions != nil {
		delete(volatileSessions, targetName)
		return true
	}

	targetNamePtr, err := syscall.UTF16PtrFromString(targetName)
	if err != nil {
		return false
	}

	r1, _, _ := procCredDeleteW.Call(
		uintptr(unsafe.Pointer(targetNamePtr)),
		uintptr(CRED_TYPE_GENERIC),
		0,
	)
	runtime.KeepAlive(targetNamePtr)

	return r1 != 0
}

func mutateSessions(target string, fn func(sessions []SessionToken) (next []SessionToken, write bool, del bool, ok bool)) bool {
	credLock.Lock()
	defer credLock.Unlock()
	sessions := credReadSessionsLocked(target)
	next, write, del, ok := fn(sessions)
	if !ok {
		return false
	}
	if del {
		return credDeleteLocked(target)
	}
	if write {
		return credWriteSessionsLocked(target, next)
	}
	return true
}

// GetTargetName: Windows Credential Manager 타깃 이름 반환
func GetTargetName() string {
	if val := os.Getenv("CHZZK_CRED_TARGET"); val != "" {
		return val
	}
	if IsPortable() {
		return CRED_TARGET_NAME + "/Portable"
	}
	return CRED_TARGET_NAME
}

// LoadConfig: 세션 목록 로드 및 현재 활성(0번째) 세션 매핑
func LoadConfig() Config {
	cachedConfigMu.RLock()
	if cachedConfig != nil {
		cfg := *cachedConfig
		cfg.Sessions = slices.Clone(cfg.Sessions)
		cachedConfigMu.RUnlock()
		return cfg
	}
	cachedConfigMu.RUnlock()

	cachedConfigMu.Lock()
	defer cachedConfigMu.Unlock()
	if cachedConfig != nil {
		cfg := *cachedConfig
		cfg.Sessions = slices.Clone(cfg.Sessions)
		return cfg
	}

	cfg := Config{NidAut: "", NidSes: "", Sessions: nil}
	sessions := CredReadSessions(GetTargetName())
	if len(sessions) > 0 {
		cfg.Sessions = slices.Clone(sessions)
		cfg.NidAut = sessions[0].NidAut
		cfg.NidSes = sessions[0].NidSes
	}

	cached := cfg
	cached.Sessions = slices.Clone(cfg.Sessions)
	cachedConfig = &cached
	return cfg
}

// SaveConfig: 신규 세션 추가 또는 활성화 (동일 토큰이면 활성화, 새 토큰이면 맨 앞 추가)
func SaveConfig(newData map[string]interface{}) (Config, bool) {
	target := GetTargetName()
	var newAut, newSes string
	if newData != nil {
		if aut, ok := newData["nid_aut"].(string); ok {
			newAut = strings.TrimSpace(aut)
		}
		if ses, ok := newData["nid_ses"].(string); ok {
			newSes = strings.TrimSpace(ses)
		}
	}

	if newAut != "" || newSes != "" {
		ok := mutateSessions(target, func(sessions []SessionToken) ([]SessionToken, bool, bool, bool) {
			newToken := SessionToken{NidAut: newAut, NidSes: newSes}
			foundIdx := -1
			for i, s := range sessions {
				if s.NidAut == newAut && s.NidSes == newSes {
					foundIdx = i
					break
				}
			}
			if foundIdx == 0 {
				return sessions, false, false, true
			}
			if foundIdx > 0 {
				next := make([]SessionToken, 0, len(sessions))
				next = append(next, sessions[foundIdx])
				next = append(next, sessions[:foundIdx]...)
				next = append(next, sessions[foundIdx+1:]...)
				return next, true, false, true
			}
			next := make([]SessionToken, 0, len(sessions)+1)
			next = append(next, newToken)
			next = append(next, sessions...)
			return next, true, false, true
		})
		if !ok {
			return LoadConfig(), false
		}
	}

	InvalidateConfigCache()
	return LoadConfig(), true
}

// ReplaceSessionTokens: 기존 세션을 제자리에서 갱신된 토큰으로 교체합니다 (중복 누적 방지).
// requireExactActive가 true이면 활성(0번) 세션의 NID_AUT·NID_SES가 모두 일치할 때만 교체합니다.
func ReplaceSessionTokens(oldAut, oldSes, newAut, newSes string, requireExactActive bool) bool {
	target := GetTargetName()
	ok := mutateSessions(target, func(sessions []SessionToken) ([]SessionToken, bool, bool, bool) {
		if len(sessions) == 0 {
			return nil, false, false, false
		}
		idx := -1
		if requireExactActive {
			if sessions[0].NidAut == oldAut && sessions[0].NidSes == oldSes {
				idx = 0
			}
		} else {
			for i, s := range sessions {
				if s.NidAut == oldAut {
					idx = i
					break
				}
			}
		}
		if idx < 0 {
			return nil, false, false, false
		}
		next := slices.Clone(sessions)
		next[idx] = SessionToken{NidAut: newAut, NidSes: newSes}
		return next, true, false, true
	})
	if !ok {
		return false
	}
	InvalidateConfigCache()
	return true
}

// SwitchSession: index번째 세션을 활성(0번) 세션으로 전환
func SwitchSession(index int, expected *[2]SessionToken) bool {
	target := GetTargetName()
	ok := mutateSessions(target, func(sessions []SessionToken) ([]SessionToken, bool, bool, bool) {
		if index < 0 || index >= len(sessions) ||
			expected != nil && (sessions[0] != expected[0] || sessions[index] != expected[1]) {
			return nil, false, false, false
		}
		if index == 0 {
			return sessions, false, false, true
		}
		newSessions := make([]SessionToken, 0, len(sessions))
		newSessions = append(newSessions, sessions[index])
		for i, s := range sessions {
			if i != index {
				newSessions = append(newSessions, s)
			}
		}
		return newSessions, true, false, true
	})
	if !ok {
		return false
	}
	InvalidateConfigCache()
	ClearApiCache()
	return true
}

// RemoveSession: index번째 세션 삭제
func RemoveSession(index int) bool {
	target := GetTargetName()
	ok := mutateSessions(target, func(sessions []SessionToken) ([]SessionToken, bool, bool, bool) {
		if index < 0 || index >= len(sessions) {
			return nil, false, false, false
		}
		newSessions := make([]SessionToken, 0, len(sessions)-1)
		for i, s := range sessions {
			if i != index {
				newSessions = append(newSessions, s)
			}
		}
		if len(newSessions) == 0 {
			return nil, false, true, true
		}
		return newSessions, true, false, true
	})
	if !ok {
		return false
	}
	InvalidateConfigCache()
	ClearApiCache()
	return true
}

// ClearConfig: 현재 활성 세션 삭제 (다중 세션일 경우 현재 활성만 제거)
func ClearConfig() bool {
	target := GetTargetName()
	ok := mutateSessions(target, func(sessions []SessionToken) ([]SessionToken, bool, bool, bool) {
		switch len(sessions) {
		case 0:
			return nil, false, false, true
		case 1:
			return nil, false, true, true
		default:
			return slices.Clone(sessions[1:]), true, false, true
		}
	})
	if !ok {
		return false
	}
	InvalidateConfigCache()
	ClearApiCache()
	return true
}

// cookieCapturingTransport: HTTP 리다이렉트 과정의 모든 홉에서 Set-Cookie 헤더를 누락 없이 캡처하는 커스텀 트랜스포트
type cookieCapturingTransport struct {
	transport http.RoundTripper
	captured  map[string]string
	mu        sync.Mutex
}

func (t *cookieCapturingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if req.URL != nil && strings.EqualFold(req.URL.Scheme, "https") && isNaverOriginHost(req.URL.Hostname()) {
		t.mu.Lock()
		for _, cookie := range resp.Cookies() {
			if cookie.Name == "NID_AUT" || cookie.Name == "NID_SES" {
				t.captured[cookie.Name] = cookie.Value
			}
		}
		t.mu.Unlock()
	}
	return resp, nil
}

// RefreshNaverSessionTokens: 장기 보관된 NID_AUT 쿠키로 최신 NID_SES를 발급받아 저장하지 않고 반환합니다.
func RefreshNaverSessionTokens(nidAut string) (newAut, newSes string, err error) {
	cleanAut := strings.TrimSpace(nidAut)
	if cleanAut == "" {
		return "", "", fmt.Errorf("유효한 NID_AUT 쿠키가 없습니다")
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return "", "", fmt.Errorf("cookiejar 생성 실패: %w", err)
	}

	capTransport := &cookieCapturingTransport{
		transport: http.DefaultTransport,
		captured:  make(map[string]string),
	}

	client := &http.Client{
		Jar:       jar,
		Transport: capTransport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("세션 갱신 리다이렉트 횟수 초과")
			}
			if req.URL == nil || !strings.EqualFold(req.URL.Scheme, "https") || !isNaverOriginHost(req.URL.Hostname()) {
				return fmt.Errorf("허용되지 않은 세션 갱신 리다이렉트 대상")
			}
			return nil
		},
	}

	nidURL, _ := url.Parse("https://nid.naver.com")
	jar.SetCookies(nidURL, []*http.Cookie{
		{
			Name:   "NID_AUT",
			Value:  cleanAut,
			Domain: ".naver.com",
			Path:   "/",
			Secure: true,
		},
	})

	refreshURL := "https://nid.naver.com/nidlogin.login?url=https%3A%2F%2Fchzzk.naver.com%2F"
	req, err := http.NewRequest("GET", refreshURL, nil)
	if err != nil {
		return "", "", fmt.Errorf("갱신 요청 생성 실패: %w", err)
	}
	req.Header.Set("User-Agent", naverUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("네이버 세션 갱신 요청 통신 실패: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()

	// 1. 트랜스포트에서 전 구간 캡처된 쿠키 확인
	capTransport.mu.Lock()
	capturedSes := capTransport.captured["NID_SES"]
	capturedAut := capTransport.captured["NID_AUT"]
	capTransport.mu.Unlock()

	// 2. 혹시 Jar 내부에 남아있는 쿠키 확인 (보조)
	if capturedSes == "" {
		for _, uStr := range []string{"https://nid.naver.com", "https://naver.com", "https://chzzk.naver.com"} {
			u, _ := url.Parse(uStr)
			for _, c := range jar.Cookies(u) {
				if c.Name == "NID_SES" && c.Value != "" {
					capturedSes = c.Value
				}
				if c.Name == "NID_AUT" && c.Value != "" {
					capturedAut = c.Value
				}
			}
		}
	}

	if capturedSes == "" {
		return "", "", fmt.Errorf("네이버 세션 갱신 실패: NID_SES가 발급되지 않았습니다 (NID_AUT 만료 또는 재로그인 필요)")
	}

	if capturedAut == "" {
		capturedAut = cleanAut
	}

	return capturedAut, capturedSes, nil
}

// RefreshNaverSession: 장기 보관된 NID_AUT 쿠키를 사용하여 최신 NID_SES 세션 쿠키를 무중단 자동 갱신합니다.
// 성공 시 기존 세션을 제자리에서 갱신하여 계정 목록에 만료 세션이 중복 누적되지 않도록 합니다.
func RefreshNaverSession(nidAut string) (newAut, newSes string, err error) {
	cleanAut := strings.TrimSpace(nidAut)
	capturedAut, capturedSes, err := RefreshNaverSessionTokens(cleanAut)
	if err != nil {
		return "", "", err
	}
	if !ReplaceSessionTokens(cleanAut, "", capturedAut, capturedSes, false) {
		LogWarn("[Auth] 갱신된 세션 저장 생략 (기존 세션을 찾을 수 없거나 저장 실패)")
		return capturedAut, capturedSes, fmt.Errorf("갱신된 세션을 저장할 수 없습니다")
	}
	LogInfo("[Auth] 네이버 세션 쿠키 자동 갱신 완료 (NID_SES 발급 성공)")
	return capturedAut, capturedSes, nil
}

const naverUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

// NaverUserStatus represents the decoded response from Naver's getUserStatus endpoint.
type NaverUserStatus struct {
	StatusCode      int
	LoggedIn        bool
	UserIdHash      string
	Nickname        string
	ProfileImageUrl string
}

// FetchNaverUserStatus queries /nng_main/v1/user/getUserStatus using the given session cookies.
func FetchNaverUserStatus(ctx context.Context, baseURL, nidAut, nidSes string) (NaverUserStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://comm-api.game.naver.com"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(baseURL, "/")+"/nng_main/v1/user/getUserStatus", nil)
	if err != nil {
		return NaverUserStatus{}, err
	}
	req.Header.Set("User-Agent", naverUserAgent)
	req.Header.Set("Cookie", fmt.Sprintf("NID_AUT=%s; NID_SES=%s", nidAut, nidSes))
	req.Header.Set("Origin", "https://chzzk.naver.com")

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return NaverUserStatus{}, err
	}
	defer resp.Body.Close()

	out := NaverUserStatus{StatusCode: resp.StatusCode}
	if resp.StatusCode != http.StatusOK {
		return out, nil
	}
	var statusResp struct {
		Content struct {
			LoggedIn        bool   `json:"loggedIn"`
			UserIdHash      string `json:"userIdHash"`
			Nickname        string `json:"nickname"`
			ProfileImageUrl string `json:"profileImageUrl"`
		} `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&statusResp); err != nil {
		return out, err
	}
	out.LoggedIn = statusResp.Content.LoggedIn
	out.UserIdHash = statusResp.Content.UserIdHash
	out.Nickname = statusResp.Content.Nickname
	out.ProfileImageUrl = statusResp.Content.ProfileImageUrl
	return out, nil
}

// CheckAndRefreshSessionOnStartup: 프로그램 시작 시 백그라운드에서 세션 유효성을 점검하고 만료 시 자동 갱신합니다.
// 세션이 이미 유효하면 확인된 userIdHash를 반환하여 중복 조회를 생략하며, 갱신이 발생하면 refreshed=true를 반환합니다.
func CheckAndRefreshSessionOnStartup(nidAut, nidSes string) (userIdHash string, refreshed bool) {
	if strings.TrimSpace(nidAut) == "" {
		return "", false
	}

	// NID_SES가 비어있으면 즉시 자동 갱신 시도
	if strings.TrimSpace(nidSes) == "" {
		LogInfo("[Auth] NID_SES 미존재 감지 -> 시작 시 자동 세션 갱신 시도")
		if _, _, err := RefreshNaverSession(nidAut); err != nil {
			LogWarn("[Auth] 시작 시 세션 자동 갱신 실패: %v", err)
			return "", false
		}
		return "", true
	}

	// NID_SES가 유효한지 사용자 상태 API(/nng_main/v1/user/getUserStatus)로 가볍게 점검
	st, err := FetchNaverUserStatus(context.Background(), "", nidAut, nidSes)
	if err != nil {
		// 네트워크 일시 오류일 수 있으므로 무시
		return "", false
	}

	if st.StatusCode == http.StatusUnauthorized {
		LogInfo("[Auth] 시작 시 세션 만료 감지 (HTTP 401) -> 자동 갱신 수행")
		if _, _, err := RefreshNaverSession(nidAut); err != nil {
			LogWarn("[Auth] 시작 시 세션 자동 갱신 실패: %v", err)
			return "", false
		}
		return "", true
	}

	if st.StatusCode == http.StatusOK {
		if st.LoggedIn {
			return st.UserIdHash, false
		}
		LogInfo("[Auth] 시작 시 세션 미인증 상태 감지 (loggedIn=false) -> 자동 갱신 수행")
		if _, _, err := RefreshNaverSession(nidAut); err != nil {
			LogWarn("[Auth] 시작 시 세션 자동 갱신 실패: %v", err)
			return "", false
		}
		return "", true
	}
	return "", false
}
