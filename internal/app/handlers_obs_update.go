package app

import (
	"chzzk-dock/internal/updater"
	"chzzk-dock/internal/obs"
	"chzzk-dock/internal/core"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

func (s *Server) handleObsBitrateTarget(w http.ResponseWriter, r *http.Request) {
	profile := r.URL.Query().Get("profile")
	respondOK(w, obs.GetObsBitrateTargets(profile))
}

// OBS reads may start at the same time from several panels. Share only the
// in-progress read; requests after it finishes and all write paths recheck.
type obsReadJob[T any] struct {
	done  chan struct{}
	value T
	ok    bool
}

type obsReadGate[T any] struct {
	mu   sync.Mutex
	jobs map[string]*obsReadJob[T]
}

func (g *obsReadGate[T]) read(ctx context.Context, key string, probe func() T) (T, bool) {
	g.mu.Lock()
	if g.jobs == nil {
		g.jobs = make(map[string]*obsReadJob[T])
	}
	if job := g.jobs[key]; job != nil {
		g.mu.Unlock()
		select {
		case <-job.done:
			if !job.ok {
				var zero T
				return zero, false
			}
			return job.value, true
		case <-ctx.Done():
			var zero T
			return zero, false
		}
	}
	job := &obsReadJob[T]{done: make(chan struct{})}
	g.jobs[key] = job
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.jobs, key)
		close(job.done)
		g.mu.Unlock()
	}()
	job.value = probe()
	job.ok = true
	return job.value, true
}

func (s *Server) handleObsWsDiagnosis(w http.ResponseWriter, r *http.Request) {
	dir := core.LoadSettings().ObsScriptsDir
	if result, ok := s.obsDiagReads.read(r.Context(), dir, obs.DiagnoseObsWebSocket); ok {
		respondOK(w, result)
	}
}

func (s *Server) obsDraftRoot() string {
	if draft := s.selectedOBSPluginDir.Load(); draft != nil {
		return *draft
	}
	return ""
}

func (s *Server) currentOBSRoot() string { return resolveOBSRoot(core.LoadSettings().ObsScriptsDir) }

func resolveOBSRoot(savedDir string) string {
	if saved := obs.ResolveExistingOBSRoot(savedDir); saved != "" {
		return saved
	}
	root, _ := obs.DetectOBSRoot()
	return root
}

func obsPluginStatus(root string) map[string]any {
	return map[string]any{
		"code":     200,
		"detected": root != "",
		"path":     root,
		"plugin":   obs.OBSPluginFor(root),
	}
}

func respondOBSPluginStatus(w http.ResponseWriter, root string) {
	respondOK(w, obsPluginStatus(root))
}

func (s *Server) handleOBSPluginStatus(w http.ResponseWriter, r *http.Request) {
	draft, saved := s.obsDraftRoot(), core.LoadSettings().ObsScriptsDir
	key := strconv.FormatUint(s.obsStatusGeneration.Load(), 10) + "\x00" + draft + "\x00" + saved
	if status, ok := s.obsStatusReads.read(r.Context(), key, func() map[string]any {
		if draft != "" {
			status := obsPluginStatus(draft)
			status["draft"] = draft != resolveOBSRoot(saved)
			return status
		}
		return obsPluginStatus(resolveOBSRoot(saved))
	}); ok {
		respondOK(w, status)
	}
}

func (s *Server) handleOBSAutoStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir     string `json:"custom_dir"`
		Enabled *bool  `json:"enabled"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	s.obsPluginMu.Lock()
	defer s.obsPluginMu.Unlock()
	if req.Enabled == nil || req.Dir == "" || (req.Dir != s.obsDraftRoot() && req.Dir != s.currentOBSRoot()) {
		respondErr(w, http.StatusBadRequest, "OBS 연결 상태를 다시 확인해 주세요.")
		return
	}
	if err := obs.SetOBSAutoStart(req.Dir, *req.Enabled); err != nil {
		respondErr(w, http.StatusConflict, "자동 시작을 변경하지 못했어요.")
		return
	}
	s.obsStatusGeneration.Add(1)
	respondOBSPluginStatus(w, req.Dir)
}

func (s *Server) handleLinkOBSPlugin(w http.ResponseWriter, r *http.Request) {
	var req obs.OBSPluginRequest
	if !bindJSON(w, r, &req) {
		return
	}
	// 사용자가 Windows 권한 요청에 응답하는 동안 기본 15초 제한을 연장합니다.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(190 * time.Second))
	s.obsPluginMu.Lock()
	defer s.obsPluginMu.Unlock()
	if req.Dir == "" || (req.Dir != s.obsDraftRoot() && req.Dir != s.currentOBSRoot()) {
		respondErr(w, http.StatusBadRequest, "설정에서 OBS 폴더를 다시 선택해 주세요.")
		return
	}
	p := obs.OBSPluginFor(req.Dir)
	if p == nil || !p.Supported || p.InstallBlocked || p.Portable != req.Portable {
		respondErr(w, http.StatusConflict, "OBS 연결 상태를 다시 확인해 주세요.")
		return
	}
	if collections := obs.OBSLegacyRegistrations(req.Dir, p.Portable); len(collections) > 0 {
		sendJSON(w, map[string]any{"code": http.StatusConflict, "legacy_collections": collections}, http.StatusConflict)
		return
	}
	if req.CheckOnly {
		respondOK(w, map[string]any{"code": http.StatusOK})
		return
	}
	if err := obs.LinkOBSPlugin(req); err != nil {
		sendJSON(w, map[string]any{
			"code":               http.StatusConflict,
			"message":            err.Error(),
			"approval_cancelled": errors.Is(err, obs.ErrOBSApprovalCancelled),
			"obs_running":        errors.Is(err, obs.ErrOBSRunning),
		}, http.StatusConflict)
		return
	}
	if _, err := core.UpdateSettings(func(st *core.AppSettings) error { st.ObsScriptsDir = req.Dir; return nil }); err != nil {
		respondErr(w, http.StatusInternalServerError, "연결했지만 OBS 폴더를 저장하지 못했어요. 설정을 확인하세요.")
		return
	}
	s.selectedOBSPluginDir.Store(nil)
	s.obsStatusGeneration.Add(1)
	respondOBSPluginStatus(w, req.Dir)
}

func (s *Server) handleBrowseObsFolder(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(190 * time.Second))
	selected, err := core.BrowseForObsFolder("OBS 폴더 선택")
	if err != nil {
		core.LogError("[OBS] [%s] 선택한 폴더 경로를 읽지 못했습니다.", core.ErrSysObsFolderReadFailed)
		sendJSON(w, map[string]any{
			"code":       http.StatusInternalServerError,
			"error_code": core.ErrSysObsFolderReadFailed,
			"message":    fmt.Sprintf("선택한 폴더 경로를 읽지 못했습니다. 다시 선택해 주세요. (오류 코드: %s)", core.ErrSysObsFolderReadFailed),
		}, http.StatusInternalServerError)
		return
	}
	if selected == "" {
		respondOK(w, map[string]any{"code": 200, "cancelled": true})
		return
	}
	resolved := obs.ResolveExistingOBSRoot(selected)
	if resolved == "" {
		respondErr(w, http.StatusBadRequest, "OBS를 찾지 못했어요. OBS 폴더를 다시 선택해 주세요.")
		return
	}
	s.obsPluginMu.Lock()
	s.selectedOBSPluginDir.Store(&resolved)
	s.obsStatusGeneration.Add(1)
	s.obsPluginMu.Unlock()
	status := obsPluginStatus(resolved)
	status["draft"] = resolved != s.currentOBSRoot()
	respondOK(w, status)
}

func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "true"
	info, err := updater.CheckForUpdate(s.appVersion, force)
	if err != nil {
		core.LogWarn("[Updater] 업데이트 확인 실패: %v", err)
		respondOK(w, map[string]any{"code": 500, "message": "업데이트 정보를 확인할 수 없습니다."})
		return
	}
	respondOK(w, map[string]any{"code": 200, "info": info})
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	progress := updater.GetUpdateProgress()
	respondOK(w, map[string]any{
		"code":     200,
		"version":  s.appVersion,
		"progress": progress,
	})
}

func (s *Server) handleExecuteUpdate(w http.ResponseWriter, r *http.Request) {
	forceInstall := r.Header.Get("X-Update-Force") == "1"
	info, err := updater.CheckForUpdate(s.appVersion, true)
	if err != nil || info == nil {
		respondErr(w, http.StatusBadGateway, "최신 버전을 확인하지 못했습니다. 다시 시도하세요.")
		return
	}
	if forceInstall {
		if !info.CanForceInstall {
			respondErr(w, http.StatusBadRequest, "지금은 일반 설치 창으로 열 수 없어요. 최신 설치 파일을 직접 받아 설치해 주세요.")
			return
		}
	} else if !info.HasUpdate {
		respondOK(w, map[string]any{"code": 200, "info": info})
		return
	}
	if r.Header.Get("X-Update-Version") != info.LatestVersion || r.Header.Get("X-Update-Channel") != string(info.Channel) {
		sendJSON(w, map[string]any{"code": 409, "info": info, "message": "업데이트 대상이 변경되었습니다. 새 버전을 확인한 뒤 다시 선택해 주세요."}, http.StatusConflict)
		return
	}
	if forceInstall {
		err = updater.ExecuteForceInstall(*info)
	} else {
		err = updater.ExecuteUpdate(*info, s.updateShutdownFn)
	}
	if err != nil {
		core.LogError("[Updater] 업데이트 실행 실패: %v", err)
		respondErr(w, http.StatusBadRequest, err.Error())
		return
	}
	respondOK(w, map[string]any{"code": 200, "info": info, "message": "업데이트 다운로드를 시작했습니다."})
}
