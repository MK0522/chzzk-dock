package core

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const DockSessionCookieName = "chzzk_dock_token"

var (
	dockSessionTokenMu sync.RWMutex
	dockSessionToken   string
	ErrBodyTooLarge    = errors.New("body exceeds maximum allowed size")
)

func generateDockSessionToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// InitDockSessionToken initializes the per-process random session token once.
func InitDockSessionToken() error {
	dockSessionTokenMu.Lock()
	defer dockSessionTokenMu.Unlock()
	if dockSessionToken != "" {
		return nil
	}
	tok, err := generateDockSessionToken()
	if err != nil {
		return err
	}
	dockSessionToken = tok
	return nil
}

// GetDockSessionToken returns the active session token, generating it lazily if needed.
func GetDockSessionToken() string {
	dockSessionTokenMu.RLock()
	tok := dockSessionToken
	dockSessionTokenMu.RUnlock()
	if tok != "" {
		return tok
	}
	dockSessionTokenMu.Lock()
	defer dockSessionTokenMu.Unlock()
	if dockSessionToken == "" {
		t, err := generateDockSessionToken()
		if err != nil {
			panic("crypto/rand failed while generating dock session token: " + err.Error())
		}
		dockSessionToken = t
	}
	return dockSessionToken
}

// SetDockSessionTokenForTest overrides the session token and returns a restore function.
func SetDockSessionTokenForTest(token string) func() {
	dockSessionTokenMu.Lock()
	prev := dockSessionToken
	dockSessionToken = token
	dockSessionTokenMu.Unlock()
	return func() {
		dockSessionTokenMu.Lock()
		dockSessionToken = prev
		dockSessionTokenMu.Unlock()
	}
}

// ValidateDockSessionToken compares candidate against the process token in constant time.
func ValidateDockSessionToken(candidate string) bool {
	if candidate == "" {
		return false
	}
	expected := GetDockSessionToken()
	if len(candidate) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(expected)) == 1
}

// SetDockSessionCookie attaches the HttpOnly Strict SameSite session token cookie.
func SetDockSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     DockSessionCookieName,
		Value:    GetDockSessionToken(),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   false,
	})
}

func writeForbiddenJSON(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code":    http.StatusForbidden,
		"message": msg,
	})
}

// ReadBodyLimited reads at most limit bytes from r, returning ErrBodyTooLarge if exceeded.
func ReadBodyLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrBodyTooLarge
	}
	return data, nil
}

type CachedResponse struct {
	Timestamp   time.Time
	Body        []byte
	Status      int
	ContentType string
}

var (
	apiCache        = make(map[string]CachedResponse)
	apiCacheMu      sync.RWMutex
	CacheTTL        = 3 * time.Second
	MaxCacheEntries = 100
)

// CheckSecurity: [SEC-03] DNS Rebinding 방어: Host 헤더 검증 (127.0.0.1, localhost, ::1 허용)
func CheckSecurity(w http.ResponseWriter, r *http.Request) bool {
	hostHeader := r.Host
	hostName := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		hostName = h
	}
	hostName = strings.ToLower(strings.TrimSpace(strings.Trim(hostName, "[]")))
	if hostName == "" || (hostName != "localhost" && hostName != "127.0.0.1" && hostName != "::1") {
		writeForbiddenJSON(w, "Forbidden Host (DNS Rebinding Protected)")
		return false
	}
	return true
}

// CheckApiAuth: [SEC-01] Local CSRF 방어: X-Requested-With 커스텀 헤더 검사
func CheckApiAuth(w http.ResponseWriter, r *http.Request) bool {
	reqWith := r.Header.Get("X-Requested-With")
	if reqWith != "ChzzkDock" {
		writeForbiddenJSON(w, "Forbidden (Missing or invalid X-Requested-With security header)")
		return false
	}
	return true
}

// CheckOriginAndFetchSite validates Origin and Sec-Fetch-Site headers when present.
func CheckOriginAndFetchSite(w http.ResponseWriter, r *http.Request, activePort int) bool {
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Scheme, "http") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			writeForbiddenJSON(w, "Forbidden (Invalid Origin)")
			return false
		}
		host := strings.ToLower(u.Hostname())
		if host != "127.0.0.1" && host != "localhost" {
			writeForbiddenJSON(w, "Forbidden (Untrusted Origin)")
			return false
		}
		expectedPort := ""
		if _, p, err := net.SplitHostPort(r.Host); err == nil {
			expectedPort = p
		} else if activePort > 0 {
			expectedPort = strconv.Itoa(activePort)
		}
		if u.Port() == "" || u.Port() != expectedPort {
			writeForbiddenJSON(w, "Forbidden (Origin port mismatch)")
			return false
		}
	}
	if fetchSite := r.Header.Get("Sec-Fetch-Site"); fetchSite != "" && fetchSite != "same-origin" {
		writeForbiddenJSON(w, "Forbidden (Cross-site request blocked)")
		return false
	}
	return true
}

// CheckSessionCookie validates the per-process HttpOnly session cookie.
func CheckSessionCookie(w http.ResponseWriter, r *http.Request) bool {
	c, err := r.Cookie(DockSessionCookieName)
	if err != nil || !ValidateDockSessionToken(c.Value) {
		writeForbiddenJSON(w, "Forbidden (Missing or invalid session token)")
		return false
	}
	return true
}

// CheckBrowserApiAuth enforces X-Requested-With, Origin/Sec-Fetch-Site, and the session cookie.
func CheckBrowserApiAuth(w http.ResponseWriter, r *http.Request, activePort int) bool {
	return CheckApiAuth(w, r) && CheckOriginAndFetchSite(w, r, activePort) && CheckSessionCookie(w, r)
}

// CheckSSEAuth enforces Origin/Sec-Fetch-Site and the session cookie for EventSource endpoints.
func CheckSSEAuth(w http.ResponseWriter, r *http.Request, activePort int) bool {
	return CheckOriginAndFetchSite(w, r, activePort) && CheckSessionCookie(w, r)
}

// GetCachedApiResponse: [LEG-01] GET 요청 인메모리 캐시 조회
func GetCachedApiResponse(method, url string) (*CachedResponse, bool) {
	if method != http.MethodGet {
		return nil, false
	}
	cacheKey := method + ":" + url

	apiCacheMu.RLock()
	item, found := apiCache[cacheKey]
	apiCacheMu.RUnlock()

	if found && time.Since(item.Timestamp) < CacheTTL {
		return &item, true
	}
	return nil, false
}

// SetCachedApiResponse: [LEG-01] GET 응답 캐시 저장 (크기 제한 포함)
func SetCachedApiResponse(method, url string, respBytes []byte, status int, contentType string) {
	if method != http.MethodGet || status != http.StatusOK {
		return
	}
	cacheKey := method + ":" + url

	apiCacheMu.Lock()
	defer apiCacheMu.Unlock()

	now := time.Now()

	// 만료된 항목 정리
	for k, v := range apiCache {
		if now.Sub(v.Timestamp) >= CacheTTL {
			delete(apiCache, k)
		}
	}

	// 최대 엔트리 초과 시 가장 오래된 항목 제거
	if len(apiCache) >= MaxCacheEntries {
		var oldestKey string
		var oldestTime time.Time
		first := true
		for k, v := range apiCache {
			if first || v.Timestamp.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.Timestamp
				first = false
			}
		}
		if oldestKey != "" {
			delete(apiCache, oldestKey)
		}
	}

	apiCache[cacheKey] = CachedResponse{
		Timestamp:   now,
		Body:        respBytes,
		Status:      status,
		ContentType: contentType,
	}
}

// ClearApiCache: 계정 전환 또는 세션 변경 시 기존 API 응답 캐시 전면 무효화
func ClearApiCache() {
	apiCacheMu.Lock()
	clear(apiCache)
	apiCacheMu.Unlock()
}

