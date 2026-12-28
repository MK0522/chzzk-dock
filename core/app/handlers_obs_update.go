package app

import (
	"chzzk-dock/core"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

func handleObsBitrateTarget(w http.ResponseWriter, r *http.Request) {
	profile := r.URL.Query().Get("profile")
	respondOK(w, core.GetObsBitrateTargets(profile))
}

// OBS reads may start at the same time from several panels. Share only the
// in-progress read; requests after it finishes and all write paths recheck.
type obsReadJob[T any] struct {
	done  chan struct{}
	value T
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
			return job.value, true
		case <-ctx.Done():
			var zero T
			return zero, false
		}
	}
	job := &obsReadJob[T]{done: make(chan struct{})}
	g.jobs[key] = job
	g.mu.Unlock()
	job.value = probe()
	g.mu.Lock()
	delete(g.jobs, key)
	close(job.done)
	g.mu.Unlock()
	return job.value, true
}

var obsDiagReads obsReadGate[core.ObsWsDiagnosis]

func handleObsWsDiagnosis(w http.ResponseWriter, r *http.Request) {
	dir := core.LoadSettings().ObsScriptsDir
	if result, ok := obsDiagReads.read(r.Context(), dir, core.DiagnoseObsWebSocket); ok {
		respondOK(w, result)
	}
}

var (
	updateShutdownFn     = exitApp
	obsPluginMu          sync.Mutex
	selectedOBSPluginDir atomic.Pointer[string]
	obsStatusReads       obsReadGate[map[string]any]
	obsStatusGeneration  atomic.Uint64
)

func obsDraftRoot() string {
	if draft := selectedOBSPluginDir.Load(); draft != nil {
		return *draft
	}
	return ""
}

func currentOBSRoot() string { return resolveOBSRoot(core.LoadSettings().ObsScriptsDir) }

func resolveOBSRoot(savedDir string) string {
	if saved := core.ResolveExistingOBSRoot(savedDir); saved != "" {
		return saved
	}
	root, _ := core.DetectOBSRoot()
	return root
}

func obsPluginStatus(root string) map[string]any {
	return map[string]any{
		"code":     200,
		"detected": root != "",
		"path":     root,
		"plugin":   core.OBSPluginFor(root),
	}
}

func respondOBSPluginStatus(w http.ResponseWriter, root string) {
	respondOK(w, obsPluginStatus(root))
}

func handleOBSPluginStatus(w http.ResponseWriter, r *http.Request) {
	draft, saved := obsDraftRoot(), core.LoadSettings().ObsScriptsDir
	key := strconv.FormatUint(obsStatusGeneration.Load(), 10) + "\x00" + draft + "\x00" + saved
	if status, ok := obsStatusReads.read(r.Context(), key, func() map[string]any {
		if draft != "" {
			return obsPluginStatus(draft)
		}
		return obsPluginStatus(resolveOBSRoot(saved))
	}); ok {
		respondOK(w, status)
	}
}

func handleOBSAutoStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir     string `json:"custom_dir"`
		Enabled *bool  `json:"enabled"`
	}
	if !bindJSON(w, r, &req) {
		return
	}
	obsPluginMu.Lock()
	defer obsPluginMu.Unlock()
	if req.Enabled == nil || req.Dir == "" || (req.Dir != obsDraftRoot() && req.Dir != currentOBSRoot()) {
		respondErr(w, http.StatusBadRequest, "OBS 연결 상태를 다시 확인해 주세요.")
		return
	}
	if err := core.SetOBSAutoStart(req.Dir, *req.Enabled); err != nil {
		respondErr(w, http.StatusConflict, "자동 시작을 변경하지 못했어요.")
		return
	}
	obsStatusGeneration.Add(1)
	respondOBSPluginStatus(w, req.Dir)
}

func handleLinkOBSPlugin(w http.ResponseWriter, r *http.Request) {
	var req core.OBSPluginRequest
	if !bindJSON(w, r, &req) {
		return
	}
	// 사용자가 Windows 권한 요청에 응답하는 동안 기본 15초 제한을 연장합니다.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(190 * time.Second))
	obsPluginMu.Lock()
	defer obsPluginMu.Unlock()
	if req.Dir == "" || (req.Dir != obsDraftRoot() && req.Dir != currentOBSRoot()) {
		respondErr(w, http.StatusBadRequest, "설정에서 OBS 폴더를 다시 선택해 주세요.")
		return
	}
	p := core.OBSPluginFor(req.Dir)
	if p == nil || !p.Supported || p.InstallBlocked || p.Portable != req.Portable {
		respondErr(w, http.StatusConflict, "OBS 연결 상태를 다시 확인해 주세요.")
		return
	}
	if collections := core.OBSLegacyRegistrations(req.Dir, p.Portable); len(collections) > 0 {
		sendJSON(w, map[string]any{"code": http.StatusConflict, "legacy_collections": collections}, http.StatusConflict)
		return
	}
	if req.CheckOnly {
		respondOK(w, map[string]any{"code": http.StatusOK})
		return
	}
	if err := core.LinkOBSPlugin(req); err != nil {
		sendJSON(w, map[string]any{
			"code":               http.StatusConflict,
			"message":            err.Error(),
			"approval_cancelled": errors.Is(err, core.ErrOBSApprovalCancelled),
			"obs_running":        errors.Is(err, core.ErrOBSRunning),
		}, http.StatusConflict)
		return
	}
	if _, err := core.UpdateSettings(func(st *core.AppSettings) error { st.ObsScriptsDir = req.Dir; return nil }); err != nil {
		respondErr(w, http.StatusInternalServerError, "연결했지만 OBS 폴더를 저장하지 못했어요. 설정을 확인하세요.")
		return
	}
	selectedOBSPluginDir.Store(nil)
	obsStatusGeneration.Add(1)
	respondOBSPluginStatus(w, req.Dir)
}

func handleBrowseObsFolder(w http.ResponseWriter, r *http.Request) {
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
	resolved := core.ResolveExistingOBSRoot(selected)
	if resolved == "" {
		respondErr(w, http.StatusBadRequest, "OBS를 찾지 못했어요. OBS 폴더를 다시 선택해 주세요.")
		return
	}
	obsPluginMu.Lock()
	selectedOBSPluginDir.Store(&resolved)
	obsStatusGeneration.Add(1)
	obsPluginMu.Unlock()
	respondOBSPluginStatus(w, resolved)
}

func handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "true"
	info, err := core.CheckForUpdate(runtimeAppVersion, force)
	if err != nil {
		core.LogWarn("[Updater] 업데이트 확인 실패: %v", err)
		respondOK(w, map[string]any{"code": 500, "message": "업데이트 정보를 확인할 수 없습니다."})
		return
	}
	respondOK(w, map[string]any{"code": 200, "info": info})
}

func handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	progress := core.GetUpdateProgress()
	respondOK(w, map[string]any{
		"code":     200,
		"version":  runtimeAppVersion,
		"progress": progress,
	})
}

func handleExecuteUpdate(w http.ResponseWriter, r *http.Request) {
	info, err := core.CheckForUpdate(runtimeAppVersion, true)
	if err != nil || info == nil {
		respondErr(w, http.StatusBadGateway, "최신 버전을 확인하지 못했습니다. 다시 시도하세요.")
		return
	}
	if !info.HasUpdate {
		respondOK(w, map[string]any{"code": 200, "info": info})
		return
	}
	if r.Header.Get("X-Update-Version") != info.LatestVersion || r.Header.Get("X-Update-Channel") != string(info.Channel) {
		sendJSON(w, map[string]any{"code": 409, "info": info, "message": "업데이트 대상이 변경되었습니다. 새 버전을 확인한 뒤 다시 선택해 주세요."}, http.StatusConflict)
		return
	}
	if err := core.ExecuteUpdate(*info, updateShutdownFn); err != nil {
		core.LogError("[Updater] 업데이트 실행 실패: %v", err)
		respondErr(w, http.StatusBadRequest, err.Error())
		return
	}
	respondOK(w, map[string]any{"code": 200, "info": info, "message": "업데이트 다운로드를 시작했습니다."})
}
