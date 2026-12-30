package app

import (
	"chzzk-dock/internal/core"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// --- [인증 및 세션 핸들러] ---

func buildMaskedConfigResponse(cfg core.Config) map[string]any {
	autMask, sesMask := "", ""
	if cfg.NidAut != "" {
		autMask = "••••••••••••••••••••••••••••••••"
	}
	if cfg.NidSes != "" {
		sesMask = "••••••••••••••••••••••••••••••••"
	}
	return map[string]any{
		"nid_aut": autMask,
		"nid_ses": sesMask,
	}
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	core.InvalidateConfigCache()
	respondOK(w, buildMaskedConfigResponse(core.LoadConfig()))
}

type SessionView struct {
	Index                 int    `json:"index"`
	ListRevision          string `json:"list_revision"`
	Active                bool   `json:"active"`
	ChannelID             string `json:"channel_id"`
	ChannelName           string `json:"channel_name"`
	ProfileImageURL       string `json:"profile_image_url"`
	FollowerCount         *int   `json:"follower_count,omitempty"`
	SubscriptionAvailable *bool  `json:"subscription_available,omitempty"`
	CheckFailed           bool   `json:"check_failed,omitempty"`
	Expired               bool   `json:"expired"`
}

func (s *Server) buildSessionViews(cfg core.Config) []SessionView {
	views := make([]SessionView, len(cfg.Sessions))
	var wg sync.WaitGroup
	for i, sess := range cfg.Sessions {
		wg.Add(1)
		go func(idx int, tok core.SessionToken) {
			defer wg.Done()
			v := SessionView{Index: idx, Active: (idx == 0)}
			cid, cname, avatar, code, _, ok := s.verifySessionUserStatus(tok.NidAut, tok.NidSes)
			if !ok {
				v.Expired = code == core.ErrAuthSessionExpired || code == core.ErrApiUnauthorized
				v.CheckFailed = !v.Expired
				v.ChannelName = "세션 만료됨"
				if v.CheckFailed {
					v.ChannelName = "확인 실패 · 다시 확인"
				}
			} else {
				v.ChannelID = cid
				v.ChannelName = cname
				v.ProfileImageURL = avatar
				if cid != "" {
					if profile, err := s.fetchChannelProfileFromChzzk(cid); err == nil && profile != nil {
						fc := profile.FollowerCount
						v.FollowerCount = &fc
						sa := profile.SubscriptionAvailable
						v.SubscriptionAvailable = &sa
					}
				}
			}
			views[idx] = v
		}(i, sess)
	}
	wg.Wait()
	return views
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	core.InvalidateConfigCache()
	cfg := core.LoadConfig()
	views := s.buildSessionViews(cfg)
	if !s.tagDockSessionList(views, cfg) {
		respondErr(w, http.StatusConflict, "계정 목록이 변경되었습니다.")
		return
	}
	respondOK(w, map[string]any{"sessions": views})
}

func (s *Server) tagDockSessionList(views []SessionView, cfg core.Config) bool {
	s.dockAccountMu.RLock()
	defer s.dockAccountMu.RUnlock()
	if !slices.Equal(cfg.Sessions, core.LoadConfig().Sessions) || s.dockLoginPending() {
		return false
	}
	_, revision := s.dockAccountSnapshot()
	for i := range views {
		views[i].ListRevision = strconv.FormatUint(revision, 10)
	}
	return true
}

func (s *Server) closeToolWebviewsLocked() {
	for stdin, child := range s.toolWebviews.inputs {
		if child.cancelWarm != nil {
			child.cancelWarm()
		}
		_, _ = stdin.Write([]byte{1})
		_ = stdin.Close()
		delete(s.toolWebviews.inputs, stdin)
	}
}

func (s *Server) readDockSessionIndex(w http.ResponseWriter, r *http.Request) (int, bool) {
	if s.dockLoginPending() {
		respondErr(w, http.StatusConflict, "로그인이 진행 중입니다.")
		return 0, false
	}
	var req struct {
		Index        *int   `json:"index"`
		ListRevision string `json:"listRevision"`
	}
	if !bindJSON(w, r, &req) {
		return 0, false
	}
	if req.Index == nil || *req.Index < 0 {
		respondErr(w, http.StatusBadRequest, "계정 번호가 올바르지 않습니다.")
		return 0, false
	}
	if !s.requireDockSessionList(w, req.ListRevision) {
		return 0, false
	}
	return *req.Index, true
}

func (s *Server) handleSwitchSession(w http.ResponseWriter, r *http.Request) {
	s.dockAccountMu.Lock()
	index, ok := s.readDockSessionIndex(w, r)
	if !ok {
		s.dockAccountMu.Unlock()
		return
	}
	if !core.SwitchSession(index, nil) {
		s.dockAccountMu.Unlock()
		respondErr(w, http.StatusNotFound, "해당 세션을 찾을 수 없습니다.")
		return
	}
	s.SetCachedActiveChannelId("")
	cfg := core.LoadConfig()
	_, startRev := s.dockAccountSnapshot()
	s.dockAccountMu.Unlock()

	cid, _, _, _, _, _ := s.verifySessionUserStatusCtx(r.Context(), cfg.NidAut, cfg.NidSes)

	s.dockAccountMu.Lock()
	curCfg := core.LoadConfig()
	_, curRev := s.dockAccountSnapshot()
	if curRev != startRev || curCfg.NidAut != cfg.NidAut || curCfg.NidSes != cfg.NidSes {
		s.dockAccountMu.Unlock()
		respondErr(w, http.StatusConflict, "계정 상태가 변경되었습니다. 다시 확인해 주세요.")
		return
	}
	s.applyDockSessionChange(cid)
	s.dockAccountMu.Unlock()
	respondOK(w, map[string]any{"code": 200, "message": "계정 전환 완료"})
}

func (s *Server) applyDockSessionChange(cid string) {
	s.SetCachedActiveChannelId("")
	s.invalidateAdReminderCache("")
	s.toolWebviews.Lock()
	s.closeToolWebviewsLocked()
	s.toolWebviews.Unlock()
	s.SetCachedActiveChannelId(cid)
	s.broadcastDockEvent("session-changed", cid)
}

func (s *Server) requireDockSessionList(w http.ResponseWriter, received string) bool {
	_, revision := s.dockAccountSnapshot()
	if received != strconv.FormatUint(revision, 10) {
		respondErr(w, http.StatusConflict, "계정 목록이 변경되었습니다. 목록을 다시 확인해 주세요.")
		return false
	}
	return true
}

func (s *Server) dockLoginPending() bool {
	s.webviewLock.Lock()
	defer s.webviewLock.Unlock()
	return s.webviewProcess != nil
}

func (s *Server) handleRemoveSession(w http.ResponseWriter, r *http.Request) {
	s.dockAccountMu.Lock()
	defer s.dockAccountMu.Unlock()
	index, ok := s.readDockSessionIndex(w, r)
	if !ok {
		return
	}
	if !core.RemoveSession(index) {
		respondErr(w, http.StatusNotFound, "해당 세션을 찾을 수 없습니다.")
		return
	}
	if index != 0 {
		s.activeChannelIDLock.Lock()
		s.advanceDockAccountRevisionLocked()
		s.activeChannelIDLock.Unlock()
	} else {
		s.SetCachedActiveChannelId("")
		s.invalidateAdReminderCache("")
		s.toolWebviews.Lock()
		s.closeToolWebviewsLocked()
		s.toolWebviews.Unlock()
		s.broadcastDockEvent("session-changed", "")
	}
	respondOK(w, map[string]any{"code": 200, "message": "계정 삭제 완료"})
}

// [보안/UX 설계] 네이버 2차 인증 기기 기억(NID_JST) 토큰을 보존하기 위해 webview_profile 폴더는 삭제하지 않습니다.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.dockAccountMu.Lock()
	defer s.dockAccountMu.Unlock()
	if s.dockLoginPending() {
		respondErr(w, http.StatusConflict, "로그인이 진행 중입니다.")
		return
	}
	var req struct {
		ListRevision string `json:"listRevision"`
	}
	if !bindJSON(w, r, &req) || !s.requireDockSessionList(w, req.ListRevision) {
		return
	}
	s.toolWebviews.Lock()
	if !core.ClearConfig() {
		s.toolWebviews.Unlock()
		respondErr(w, http.StatusInternalServerError, "로그아웃을 저장할 수 없습니다.")
		return
	}
	s.SetCachedActiveChannelId("")
	s.invalidateAdReminderCache("")
	s.closeToolWebviewsLocked()
	s.toolWebviews.Unlock()
	s.broadcastDockEvent("session-changed", "")
	respondOK(w, map[string]any{"code": 200, "message": "성공적으로 로그아웃되었습니다."})
}

type webviewStderr struct {
	pending        string
	loginCompleted bool
	loginError     string
}

func isSubprocessErrorLine(line string) bool {
	lower := strings.ToLower(line)
	for _, kw := range []string{"error", "failed", "fatal", "오류", "실패"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func (w *webviewStderr) Write(p []byte) (int, error) {
	w.pending += string(p)
	for {
		line, rest, complete := strings.Cut(w.pending, "\n")
		if !complete {
			return len(p), nil
		}
		w.pending = rest
		line = strings.TrimRight(line, "\r")
		switch line {
		case "CHZZK_LOGIN_COMPLETED":
			w.loginCompleted = true
			w.loginError = ""
			continue
		case "CHZZK_LOGIN_FAILED:" + core.ErrAuthCookieReadFailed, "CHZZK_LOGIN_FAILED:" + core.ErrAuthVaultAccessFailed:
			w.loginError = strings.TrimPrefix(line, "CHZZK_LOGIN_FAILED:")
			continue
		}
		switch {
		case strings.HasPrefix(line, "[Watchdog] "):
			core.LogWarn("%s", line)
		case strings.HasPrefix(line, "Exception "),
			strings.HasPrefix(line, "panic:"):
			core.LogError("[Subprocess] %s", line)
		case strings.Contains(line, "[Webview"),
			strings.Contains(line, "[Login Webview]"),
			strings.Contains(line, "[Chat Webview]"),
			strings.Contains(line, "[Remote Webview]"),
			strings.Contains(line, "[Custom Remote Webview]"),
			strings.Contains(line, "[Credentials]"),
			strings.Contains(line, "[WebView2]"):
			if isSubprocessErrorLine(line) {
				core.LogError("[Subprocess] %s", line)
			} else {
				core.LogInfo("[Subprocess] %s", line)
			}
		default:
			if isSubprocessErrorLine(line) {
				core.LogError("[Subprocess] %s", line)
			}
		}
	}
}

func startWebview(cmd *exec.Cmd) error {
	logPipe := &webviewStderr{}
	if cmd.Stdout == nil {
		cmd.Stdout = logPipe
	}
	if cmd.Stderr == nil {
		cmd.Stderr = logPipe
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	procAllowSetForegroundWindow.Call(uintptr(cmd.Process.Pid))
	return nil
}

func (s *Server) handleLoginWebview(w http.ResponseWriter, r *http.Request) {
	s.dockAccountMu.Lock()
	defer s.dockAccountMu.Unlock()
	core.LogInfo("[Auth] /login-webview 요청 수신")
	s.webviewLock.Lock()
	if s.webviewProcess != nil {
		s.webviewLock.Unlock()
		core.LogWarn("[Auth] /login-webview: 이미 네이버 로그인 창이 열려 있습니다.")
		respondOK(w, map[string]any{
			"status":  "already_open",
			"message": "이미 네이버 로그인 창이 열려 있습니다.",
		})
		return
	}

	exePath, err := os.Executable()
	if err != nil {
		s.webviewLock.Unlock()
		core.LogError("[Auth] /login-webview: 실행 파일 경로 확인 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "실행 파일 경로를 찾을 수 없습니다.")
		return
	}

	cmd := s.newLoginCommand(exePath)
	loginOutput := &webviewStderr{}
	cmd.Stdout, cmd.Stderr = loginOutput, loginOutput
	s.lastLoginCompleted = false
	s.lastLoginError = ""
	if err := startWebview(cmd); err != nil {
		s.webviewLock.Unlock()
		core.LogError("[Auth] /login-webview: 로그인 서브프로세스 시작 실패: %v", err)
		respondErr(w, http.StatusInternalServerError, "로그인 웹뷰를 시작할 수 없습니다.")
		return
	}
	s.webviewProcess = cmd
	waitCh := make(chan struct{})
	s.webviewWaitCh = waitCh
	go func() {
		waitErr := cmd.Wait()
		if waitErr != nil {
			core.LogError("[Auth] /login-webview: 로그인 서브프로세스 비정상 종료: %v", waitErr)
		}
		s.dockAccountMu.Lock()
		s.webviewLock.Lock()
		s.lastLoginCompleted = loginOutput.loginCompleted
		s.lastLoginError = loginOutput.loginError
		if s.webviewProcess == cmd {
			s.webviewProcess = nil
		}
		if s.webviewWaitCh == waitCh {
			s.webviewWaitCh = nil
		}
		s.webviewLock.Unlock()
		core.InvalidateConfigCache()
		cfg := core.LoadConfig()
		_, startRev := s.dockAccountSnapshot()
		close(waitCh)
		s.dockAccountMu.Unlock()
		if loginOutput.loginError != "" {
			core.LogError("[Auth] [%s] 로그인 정보 연동 실패", loginOutput.loginError)
			return
		}

		if cfg.NidAut == "" || cfg.NidSes == "" {
			return
		}
		cid, _, _, ok := s.fetchSessionUserStatus(cfg.NidAut, cfg.NidSes)
		if !ok || cid == "" {
			return
		}

		s.dockAccountMu.Lock()
		curCfg := core.LoadConfig()
		_, curRev := s.dockAccountSnapshot()
		if curRev == startRev && curCfg.NidAut == cfg.NidAut && curCfg.NidSes == cfg.NidSes {
			if loginOutput.loginCompleted {
				s.applyDockSessionChange(cid)
			} else {
				s.SetCachedActiveChannelId(cid)
			}
		}
		s.dockAccountMu.Unlock()
	}()
	s.webviewLock.Unlock()
	core.LogInfo("[Auth] /login-webview: 로그인 서브프로세스 시작 완료 (PID: %d)", cmd.Process.Pid)

	respondOK(w, map[string]any{
		"status":  "started",
		"message": "네이버 로그인 웹뷰 창이 열렸습니다.",
	})
}

func (s *Server) handleLoginWait(w http.ResponseWriter, r *http.Request) {
	// startup.go 서버의 WriteTimeout(15초)으로 인해 180초 로그인 대기 중 소켓이 끊기지 않도록 응답 마감 시한 연장
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(190 * time.Second))

	s.webviewLock.Lock()
	waitCh := s.webviewWaitCh
	s.webviewLock.Unlock()

	if waitCh != nil {
		core.LogInfo("[Auth] /login-wait 대기 시작")
		timer := time.NewTimer(180 * time.Second)
		defer timer.Stop()
		select {
		case <-waitCh:
			core.LogInfo("[Auth] /login-wait: 로그인 프로세스 종료 감지")
		case <-r.Context().Done():
			core.LogInfo("[Auth] /login-wait: 클라이언트 연결 종료로 대기 중단")
			return
		case <-timer.C:
			respondOK(w, map[string]any{"status": "pending"})
			return
		}
	}
	core.InvalidateConfigCache()
	s.webviewLock.Lock()
	completed, loginError := s.lastLoginCompleted, s.lastLoginError
	s.webviewLock.Unlock()
	if loginError != "" {
		msg := "로그인 정보를 읽지 못했습니다."
		if loginError == core.ErrAuthVaultAccessFailed {
			msg = "Windows 자격 증명 관리자에 로그인 정보를 저장하지 못했습니다."
		}
		respondOK(w, map[string]any{
			"status":     "invalid_session",
			"error_code": loginError,
			"message":    fmt.Sprintf("%s 다시 로그인해 주세요. (오류 코드: %s)", msg, loginError),
		})
		return
	}
	cfg := core.LoadConfig()
	if waitCh == nil && (cfg.NidAut == "" || cfg.NidSes == "") {
		respondOK(w, map[string]any{"status": "closed", "message": "로그인 창이 열려있지 않습니다."})
		return
	}
	if !completed {
		respondOK(w, map[string]any{"status": "closed", "message": "로그인 창이 닫혔습니다."})
		return
	}
	if cfg.NidAut != "" && cfg.NidSes != "" {
		cid, cname, _, errCode, detail, ok := s.verifySessionUserStatusCtx(r.Context(), cfg.NidAut, cfg.NidSes)
		if !ok {
			core.LogWarn("[Auth] [%s] /login-wait: 세션 검증 실패 (%s)", errCode, detail)
			respondOK(w, map[string]any{
				"status":     "invalid_session",
				"error_code": errCode,
				"message":    fmt.Sprintf("로그인 상태를 확인할 수 없습니다. 잠시 후 다시 시도하거나 문제가 계속되면 로그를 전달해 주세요. (오류 코드: %s)", errCode),
			})
			return
		}
		if cname != "" {
			core.LogInfo("[Auth] /login-wait: 네이버 로그인 연동 성공 -> 스트리머 '%s' (채널 ID: %s)", cname, cid)
		} else {
			core.LogInfo("[Auth] /login-wait: 네이버 로그인 세션 쿠키 연동 성공")
		}
		respondOK(w, map[string]any{
			"status": "completed",
			"config": map[string]string{
				"nid_aut": "••••••••••••••••••••••••••••••••",
				"nid_ses": "••••••••••••••••••••••••••••••••",
			},
		})
	} else {
		core.LogWarn("[Auth] /login-wait: 쿠키 미취득 상태로 창 닫힘")
		respondOK(w, map[string]any{
			"status":  "closed",
			"message": "로그인 창이 닫혔습니다.",
		})
	}
}

var channelIdRegex = regexp.MustCompile(`^[a-zA-Z0-9_-]{16,64}$`)

// SetCachedActiveChannelId: 현재 활성 계정의 채널 ID를 백엔드 메모리에 캐시
func (s *Server) SetCachedActiveChannelId(cid string) {
	s.activeChannelIDLock.Lock()
	if s.cachedActiveChannelID != cid || cid == "" {
		s.cachedActiveChannelID = cid
		s.advanceDockAccountRevisionLocked()
	}
	s.activeChannelIDLock.Unlock()
}

// GetCachedActiveChannelId: 백엔드 메모리에 캐시된 활성 계정의 채널 ID 반환
func (s *Server) GetCachedActiveChannelId() string {
	cid, _ := s.dockAccountSnapshot()
	return cid
}

func (s *Server) dockAccountSnapshot() (string, uint64) {
	s.activeChannelIDLock.RLock()
	defer s.activeChannelIDLock.RUnlock()
	return s.cachedActiveChannelID, s.cachedAccountRevision
}

func (s *Server) cacheVerifiedChannel(cfg core.Config, revision uint64, cid string) bool {
	s.activeChannelIDLock.Lock()
	defer s.activeChannelIDLock.Unlock()
	active := core.LoadConfig()
	if s.cachedAccountRevision != revision || active.NidAut != cfg.NidAut || active.NidSes != cfg.NidSes {
		return false
	}
	if s.cachedActiveChannelID != cid {
		s.cachedActiveChannelID = cid
		s.advanceDockAccountRevisionLocked()
	}
	return true
}

// resolveActiveChannelId: 백엔드 캐시 또는 활성 세션 쿠키에서 채널 ID를 단일 경로로 조회·캐싱
func (s *Server) resolveActiveChannelId() string {
	if cached, revision := s.dockAccountSnapshot(); cached != "" {
		return cached
	} else {
		cfg := core.LoadConfig()
		if cfg.NidAut != "" && cfg.NidSes != "" {
			if cid, _, _, ok := s.fetchSessionUserStatus(cfg.NidAut, cfg.NidSes); ok && cid != "" && s.cacheVerifiedChannel(cfg, revision, cid) {
				return cid
			}
		}
	}
	return s.GetCachedActiveChannelId()
}

// resolveChannelIdFromRequest: 클라이언트 전달 channelId 또는 백엔드 캐시된 활성 채널 ID 해석 (외부 통신 지연 제거)
func (s *Server) resolveChannelIdFromRequest(r *http.Request) string {
	// 1. 요청 파라미터로 명시 전달된 channelId 우선 (영숫자/언더스코어/하이픈 정규식 형식 검증)
	channelId := strings.TrimSpace(r.URL.Query().Get("channelId"))
	if channelId != "" && channelIdRegex.MatchString(channelId) {
		return channelId
	}

	// 2. 활성 세션 채널 ID 폴백
	return s.resolveActiveChannelId()
}
