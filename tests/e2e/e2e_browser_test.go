//go:build windows && e2e

package e2e

import (
	"chzzk-dock/internal/updater"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"chzzk-dock/internal/app"
	"chzzk-dock/internal/core"
)

// Redirect only the fixture's exact GitHub release asset to its loopback server.
// This keeps production capability parsing and execution active in browser tests.
type e2eReleaseTransport struct {
	base string
	next http.RoundTripper
}

func (rt e2eReleaseTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "github.com" && strings.HasPrefix(r.URL.Path, "/MK0522/chzzk-dock/releases/download/") {
		file := "/download"
		if strings.Contains(r.URL.Path, "/v9.9.8/") {
			file = "/withdrawn"
		}
		target, e := url.Parse(rt.base + file)
		if e != nil {
			return nil, e
		}
		cp := r.Clone(r.Context())
		cp.URL = target
		cp.Host = target.Host
		return rt.next.RoundTrip(cp)
	}
	return rt.next.RoundTrip(r)
}

func TestE2ERealDockServerHelper(t *testing.T) {
	if os.Getenv("CHZZK_E2E_ROLE") != "real_dock_server" {
		return
	}
	core.InitProcessJobObject()

	port, err := strconv.Atoi(os.Getenv("CHZZK_E2E_PORT"))
	if err != nil || port <= 0 {
		t.Fatalf("invalid CHZZK_E2E_PORT: %v", err)
	}

	if relAPI := os.Getenv("CHZZK_E2E_RELEASE_API"); relAPI != "" {
		updater.GithubReleasesAPI = relAPI
		updater.CheckElevated = func() bool { return false }
		http.DefaultTransport = e2eReleaseTransport{strings.TrimSuffix(relAPI, "/releases/latest"), http.DefaultTransport}
	}
	stubAPI := os.Getenv("CHZZK_E2E_STUB_API")
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("listen failed on %d: %v", port, err)
	}

	var httpSrv *http.Server
	srv := app.NewServer(app.ServerConfig{
		Resources:           os.DirFS("../.."),
		AppVersion:          os.Getenv("CHZZK_E2E_VERSION"),
		Port:                port,
		ChzzkAPIBaseURL:     stubAPI,
		NaverGameAPIBaseURL: stubAPI,
		OnUpdateShutdown: func() {
			_ = ln.Close()
			if httpSrv != nil {
				_ = httpSrv.Close()
			}
			os.Exit(0)
		},
	})
	if os.Getenv("CHZZK_E2E_LOGIN") == "1" {
		seedTestSessions(t, srv, core.SessionToken{NidAut: "e2e-aut", NidSes: "e2e-ses"})
	}
	core.SetAppVersion(srv.AppVersion())

	httpSrv = &http.Server{
		Handler:      srv.Handler(),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	fmt.Printf("READY:%d:%s\n", port, srv.AppVersion())
	_ = httpSrv.Serve(ln)
	os.Exit(0)
}

func reserveLocalPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to reserve local port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func buildMockInstallerExe(t *testing.T, testBin string) ([]byte, string) {
	t.Helper()
	data, err := os.ReadFile(testBin)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return data, "sha256:" + hex.EncodeToString(sum[:])
}

func findBrowserBinary(t *testing.T) string {
	t.Helper()
	candidates := []string{
		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if os.Getenv("CI") != "" {
		t.Fatal("headless browser (Chrome/Edge) not installed")
	}
	t.Skip("headless browser (Chrome/Edge) not installed")
	return ""
}

func startE2EDockServer(t *testing.T, testBin string, port int, version, localAppData, tempDir, releaseAPI, stubAPI string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(testBin, "-test.run=^TestE2ERealDockServerHelper$")
	cmd.Env = append(os.Environ(),
		"CHZZK_E2E_ROLE=real_dock_server",
		fmt.Sprintf("CHZZK_E2E_PORT=%d", port),
		"CHZZK_E2E_VERSION="+version,
		"LOCALAPPDATA="+localAppData,
		"TEMP="+tempDir,
		"TMP="+tempDir,
		"CHZZK_E2E_RELEASE_API="+releaseAPI,
		"CHZZK_E2E_STUB_API="+stubAPI,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	readyCh := make(chan string, 1)
	go func() {
		buf := make([]byte, 1024)
		var acc string
		signaled := false
		for {
			n, rErr := stdout.Read(buf)
			if n > 0 {
				chunk := string(buf[:n])
				fmt.Fprintf(os.Stderr, "[dock-%s] %s", version, chunk)
				if !signaled {
					acc += chunk
					if strings.Contains(acc, "READY:") {
						signaled = true
						readyCh <- acc
					}
				}
			}
			if rErr != nil {
				if !signaled {
					readyCh <- ""
				}
				return
			}
		}
	}()

	select {
	case out := <-readyCh:
		if !strings.Contains(out, "READY:") {
			_ = cmd.Process.Kill()
			t.Fatalf("dock server failed to start (output=%q)", out)
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("dock server start timed out")
	}
	return cmd
}

const e2eDriverJS = `
const { spawn } = require('node:child_process');
const assert = require('node:assert/strict');

const [,, browserBin, userDataDir, mode, baseUrl] = process.argv;

function launchBrowser() {
  return new Promise((resolve, reject) => {
    const proc = spawn(browserBin, [
      '--headless=new',
      '--disable-gpu',
      '--disable-background-timer-throttling',
      '--disable-renderer-backgrounding',
      '--disable-backgrounding-occluded-windows',
      '--no-first-run',
      '--no-default-browser-check',
      '--remote-debugging-port=0',
      '--user-data-dir=' + userDataDir,
      'about:blank'
    ], { stdio: ['ignore', 'ignore', 'pipe'] });

    let stderr = '';
    const timer = setTimeout(() => {
      proc.kill();
      reject(new Error('Browser launch timeout: ' + stderr));
    }, 10000);

    proc.stderr.on('data', chunk => {
      stderr += chunk.toString();
      const m = stderr.match(/DevTools listening on (ws:\/\/127\.0\.0\.1:(\d+)\/[^\r\n]+)/);
      if (m) {
        clearTimeout(timer);
        resolve({ proc, port: Number(m[2]) });
      }
    });
  });
}

async function connectPage(cdpPort, targetId) {
  const res = await fetch('http://127.0.0.1:' + cdpPort + '/json/list');
  const pages = await res.json();
  const page = pages.find(p => targetId ? p.id === targetId : p.type === 'page') || pages[0];
  const ws = new WebSocket(page.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    ws.addEventListener('open', resolve, { once: true });
    ws.addEventListener('error', reject, { once: true });
  });

  let seq = 0;
  const pending = new Map();
  const listeners = new Map();
  ws.addEventListener('message', ev => {
    const msg = JSON.parse(ev.data);
    if (msg.id && pending.has(msg.id)) {
      const { resolve, reject } = pending.get(msg.id);
      pending.delete(msg.id);
      if (msg.error) reject(new Error(msg.error.message));
      else resolve(msg.result);
    } else if (msg.method && listeners.has(msg.method)) {
      for (const fn of listeners.get(msg.method)) fn(msg.params);
    }
  });

  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++seq;
    pending.set(id, { resolve, reject });
    ws.send(JSON.stringify({ id, method, params }));
  });
  const on = (method, fn) => {
    if (!listeners.has(method)) listeners.set(method, new Set());
    listeners.get(method).add(fn);
    return () => listeners.get(method)?.delete(fn);
  };
  const evalJS = async (expression) => {
    const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error('JS exception: ' + JSON.stringify(r.exceptionDetails));
    return r.result?.value;
  };
  const waitFor = async (fnExpr, timeoutMs = 15000, intervalMs = 100) => {
    const start = Date.now();
    while (Date.now() - start < timeoutMs) {
      const val = await evalJS(fnExpr);
      if (val) return val;
      await new Promise(r => setTimeout(r, intervalMs));
    }
    throw new Error('Timeout waiting for: ' + fnExpr);
  };
  const waitLoad = (timeoutMs = 20000) => new Promise((resolve, reject) => {
    const t = setTimeout(() => { off(); reject(new Error('Timeout waiting for Page.loadEventFired')); }, timeoutMs);
    const off = on('Page.loadEventFired', () => { clearTimeout(t); off(); resolve(); });
  });

  await send('Page.enable');
  await send('Runtime.enable');
  return { ws, send, on, evalJS, waitFor, waitLoad };
}

(async () => {
  const { proc, port } = await launchBrowser();
  try {
    const cdp = await connectPage(port);
    const runtimeErrors = [];
    if (mode === 'main-dock-features') {
      await cdp.send('Emulation.setDeviceMetricsOverride', { width: 426, height: 700, deviceScaleFactor: 1, mobile: false });
      cdp.on('Runtime.exceptionThrown', (ev) => runtimeErrors.push(ev.exceptionDetails?.text || 'exception'));
    }
    const initialLoad = cdp.waitLoad();
    await cdp.send('Page.navigate', { url: baseUrl });
    await initialLoad;

    if (mode === 'settings-recovery') {
      await cdp.waitFor("typeof renderUpdateActions === 'function' && !isCheckingUpdate");
      const run = async () => {
        const byId = id => document.getElementById(id);
        const original = apiFetch;
        const flags = [];
        const accounts = [{index:0,active:true,expired:true,list_revision:'1'}, {index:1,channel_id:'test',channel_name:'Test',list_revision:'1'}];
        userChannelId = '';
        currentChannelName = '';
        cachedSessions = accounts;
        updateLiveStatusUI(false);
        const picker = byId('header-channel-name').style.display === 'inline-flex' && byId('header-channel-text').textContent === '저장 계정 선택';
        byId('channel-popover-menu').classList.remove('hidden');
        renderSessionItems(accounts);
        const second = () => byId('channel-list-items').children[1].querySelector('button');
        second().focus();
        renderSessionItems(accounts);
        const focusSaved = document.activeElement === second() && second().textContent.includes('Test');
        byId('channel-popover-menu').classList.add('hidden');
        let progress = {active:true, percent:50, target_version:'v9.9.10', update_channel:'stable', force:true};
        apiFetch = async (url, opts) => {
          if (url === '/execute-update') flags.push(opts.headers['X-Update-Force']);
          if (url === '/update-status') return Response.json({progress, version:'v9.9.9'});
          if (['/execute-update', '/app-settings','/check-port'].includes(url)) return Response.json({}, {status:502});
          return original(url,opts);
        };
        await checkForUpdate();
        const pct = byId('update-percent-text').textContent;
        progress = {done:true, force:true};
        await pollUpdateStatusOnce();
        const closed = byId('modal-updater').classList.contains('hidden') && !isUpdateInProgress;
        await executeInstall(true);
        const label = byId('btn-start-update-label').textContent;
        byId('btn-start-update-label').closest('button').click();
        await new Promise(resolve => setTimeout(resolve, 50));
        closeUpdateModal();
        setThemeMode('dark',false);
        setThemeMode('light');
        applySavedDockControls({watchdog_timeout_sec:60});
        await onWatchdogTimeoutChange('-1');
        byId('input-custom-port').value = '8081x';
        await checkCustomPort();
        const invalid = byId('port-check-result').textContent.includes('숫자');
        byId('input-custom-port').value = '8081';
        await checkCustomPort();
        const failed = byId('port-check-result').textContent.includes('실패');
        currentObsStatus = {path:'test',plugin:{supported:true,installed:true,linked:true,upgrade_required:true}};
        renderOBSLegacyWarning('test',['test']);
        const warning = !byId('obs-legacy-warning').hidden;
        currentObsStatus = {path:'other',draft:true,plugin:{supported:true,installed:true,linked:true}};
        updateObsPluginUI();
        const draft = !byId('btn-obs-script-action').hidden;
        currentObsStatus = {path:'other',plugin:{supported:false,warning:'test'}};
        updateObsPluginUI();
        const manual = byId('obs-script-next-step').textContent.includes('브라우저 독');
        apiFetch = original;
        return {picker,focusSaved,pct,closed,label,flags,theme:currentThemeMode,timeout:[byId('select-watchdog-timeout').value,byId('input-custom-watchdog').value],invalid,failed,warning,draft,manual};
      };
      assert.deepEqual(await cdp.evalJS('('+run+')()'), {picker:true,focusSaved:true,pct:'50%',closed:true,label:'일반 설치기 다시 열기',flags:['1','1'],theme:'dark',timeout:['custom','60'],invalid:true,failed:true,warning:true,draft:true,manual:true});
      const upgradeFixture = async () => {
        if(document.getElementById('settings-panel').classList.contains('open')) toggleSettings();
        const base={supported:true,installed:false,linked:true,upgrade_required:true,install_blocked:false,portable:false,executable:'C:/fixture/chzzk-dock.exe',dll:'C:/fixture/chzzk-dock.dll'};
        const old={code:200,detected:true,path:'C:/fixture/obs-studio',plugin:base};
        const pref={obs_connect_intro_hidden:false,obs_connect_intro_snoozed:false};
        window.obsUpgradeFixture={original:apiFetch,calls:[],old};
        apiFetch=async(url,options)=>{
          if(url.startsWith('/obs-plugin/status'))return Response.json(old);
          if(url==='/obs-plugin/link'){
            const body=JSON.parse(options.body);window.obsUpgradeFixture.calls.push(body);
            if(!body.check_only)throw new Error('unexpected OBS write');
            return Response.json({code:200});
          }
          return window.obsUpgradeFixture.original(url,options);
        };
        const intro=document.getElementById('obs-connect-intro');
        const modes=[{...old,plugin:{...base,installed:true,upgrade_required:false}}, {...old,plugin:{...base,warning:'unknown'}}, {...old,plugin:{...base,install_blocked:true}}];
        for(const state of modes){intro.hidden=true;currentObsStatus=state;showObsConnectIntro([pref,state]);if(!intro.hidden)throw new Error('banner incorrectly shown');}
        currentObsStatus=old;showObsConnectIntro([pref,old]);
        return {shown:!intro.hidden,mode:intro.dataset.action,message:document.getElementById('obs-connect-intro-message').textContent,button:document.getElementById('obs-connect-intro-action').textContent,calls:window.obsUpgradeFixture.calls.length};
      };
      assert.deepEqual(await cdp.evalJS('('+upgradeFixture+')()'),{shown:true,mode:'upgrade',message:'OBS 플러그인을 업데이트하시겠습니까?',button:'업데이트',calls:0});
      await cdp.evalJS("document.getElementById('obs-connect-intro-action').click()");
      await cdp.waitFor("!document.getElementById('modal-custom-confirm').classList.contains('hidden') && document.getElementById('confirm-modal-title').textContent.includes('업데이트')");
      await cdp.evalJS("document.getElementById('confirm-modal-buttons').firstElementChild.click()");
      await cdp.waitFor("document.getElementById('modal-custom-confirm').classList.contains('hidden') && !obsPluginBusy");
      assert.deepEqual(await cdp.evalJS("window.obsUpgradeFixture.calls"),[{custom_dir:'C:/fixture/obs-studio',install:false,upgrade:true,portable:false,check_only:true}]);
      await cdp.evalJS("apiFetch=window.obsUpgradeFixture.original; if(document.getElementById('settings-panel').classList.contains('open'))toggleSettings()");
      await cdp.send('Emulation.setDeviceMetricsOverride', { width: 260, height: 700, deviceScaleFactor: 1, mobile: false });
      await cdp.evalJS("toggleUrlsPanel('layers')");
      await cdp.waitFor("document.getElementById('add')?.offsetWidth > 0 && !document.getElementById('add').disabled");
      await cdp.evalJS("document.getElementById('add').click();document.getElementById('add-chzzk-pill').hidden=false");
      await cdp.waitFor("!document.getElementById('overlay-add-menu').hidden");
      await new Promise(resolve => setTimeout(resolve, 400));
      const menuBounds = await cdp.evalJS("(()=>{const m=document.getElementById('overlay-add-menu');return {width:m.offsetWidth,scroll:m.scrollWidth,client:m.clientWidth,right:m.getBoundingClientRect().right,viewport:innerWidth}})()");
      assert(menuBounds.width>0 && menuBounds.scroll<=menuBounds.client && menuBounds.right<=menuBounds.viewport, 'overlay add menu must fit the dock: '+JSON.stringify(menuBounds));
    } else if (mode === 'update-channel-peer') {
      const prompt = "!document.getElementById('modal-updater').classList.contains('hidden') && document.getElementById('update-latest-ver').textContent";
      await cdp.waitFor("(" + prompt + ") === 'v9.9.9'");
      const { targetId } = await cdp.send('Target.createTarget', {url: 'about:blank'});
      const peer = await connectPage(port, targetId);
      const loaded = peer.waitLoad();
      await peer.send('Page.navigate', {url: baseUrl});
      await loaded;
      await peer.waitFor("(" + prompt + ") === 'v9.9.9'");
      for (const channel of ['rc', 'preview']) {
        await peer.evalJS("saveUpdateChannelSetting('" + channel + "')");
        await cdp.waitFor("document.getElementById('select-update-channel').value === '" + channel + "'");
        await cdp.waitFor("(" + prompt + ") === 'v9.9.10-rc1'", 5000);
      }
      const status = await cdp.evalJS("apiFetch('/execute-update',{method:'POST', headers:{'X-Update-Version':'v9.9.10-rc1','X-Update-Channel':'rc'}}).then(r=>r.status)");
      assert.equal(status, 409);
      assert.equal(await cdp.evalJS("apiFetch('/update-status').then(r=>r.json()).then(s=>s.progress.active)"), false);
      peer.ws.close();
    } else if (mode === 'update-foreground' || mode === 'update-background') {
      await cdp.waitFor("!document.getElementById('modal-updater').classList.contains('hidden')");
      if (mode === 'update-foreground') {
        assert.equal(await cdp.evalJS("document.getElementById('update-channel').textContent"), 'RC');
        await cdp.waitFor("document.getElementById('label-run-update').textContent.includes('v9.9.8') && document.getElementById('btn-check-update').classList.contains('hidden')");
        await cdp.evalJS("closeUpdateModal(); document.getElementById('btn-run-update').click()");
        await cdp.waitFor("document.getElementById('label-run-update').textContent.includes('v9.9.9')");
        await cdp.waitFor("!document.getElementById('update-prompt-view').classList.contains('hidden') && document.getElementById('update-latest-ver').textContent === 'v9.9.9'");
        await cdp.evalJS("document.getElementById('btn-start-update-label').closest('button').click()");
      } else {
        await cdp.evalJS("document.getElementById('btn-start-update-label').closest('button').click()");
      }
      await cdp.waitFor("!document.getElementById('update-progress-view').classList.contains('hidden')");

      // 실제 다운로드 진행률(>0%) 관측
      const seenPct = await cdp.waitFor("(() => { const pct = parseInt(document.getElementById('update-percent-text').textContent, 10); return pct > 0 ? pct : 0; })()");
      assert(seenPct > 0, 'expected download percent > 0');

      if (mode === 'update-background') {
        await cdp.evalJS("document.getElementById('btn-update-cancel').click()");
        await cdp.waitFor("document.getElementById('modal-updater').classList.contains('hidden')");
      }

      // 부모 Go 테스트에 v1 종료 확인 및 v2 기동 지시를 알리고, 자동 새로고침 이벤트를 대기
      const reloadPromise = cdp.waitLoad(25000);
      console.log('DRIVER_READY_FOR_RESTART');

      // 서버 다운~재기동 중 절대 0%로 회귀하지 않는지 체크 (foreground 모드)
      if (mode === 'update-foreground') {
        let minAfterStart = 100;
        const stopAt = Date.now() + 900;
        while (Date.now() < stopAt) {
          try {
            const pct = await cdp.evalJS("parseInt(document.getElementById('update-percent-text')?.textContent || '100', 10)");
            if (!Number.isNaN(pct) && pct < minAfterStart) minAfterStart = pct;
          } catch {}
          await new Promise(r => setTimeout(r, 80));
        }
        assert(minAfterStart >= seenPct, 'progress must never revert to 0% during restart (got ' + minAfterStart + ')');
      }

      await reloadPromise;
      await cdp.waitFor("document.getElementById('label-update-status').textContent.includes('v9.9.9')");
      await cdp.waitFor("document.getElementById('update-channel').textContent === '안정' && document.getElementById('btn-run-update').classList.contains('hidden')");
      await cdp.waitFor("document.getElementById('toast-container').textContent.includes('업데이트 완료')");
      assert.equal(await cdp.evalJS("document.getElementById('modal-updater').classList.contains('hidden')"), true);
      if (mode === 'update-foreground') {
        await cdp.waitFor("!isCheckingUpdate");
        assert.deepEqual(await cdp.evalJS("(()=>{renderUpdateActions({current_version:'v1.0.0-alpha1', portable:true, has_update:false, unavailable_reason:'이 릴리스에서 Windows 포터블 ZIP 하나를 확인할 수 없습니다.'});return [document.getElementById('update-channel').textContent,document.getElementById('update-availability').textContent.includes('포터블 ZIP') && document.getElementById('btn-run-update').classList.contains('hidden') && !document.getElementById('btn-check-update').classList.contains('hidden')];})()"), ['알파',true]);
        assert.equal(await cdp.evalJS("(()=>{renderUpdateActions({current_version:'v1.0.0-alpha1', latest_version:'v1.0.1', portable:true, has_update:true}); openUpdateModal();return document.getElementById('btn-start-update-label').textContent;})()"), '업데이트 후 다시 시작');
      }
    } else if (mode === 'update-corrupt-error') {
      await cdp.waitFor("!document.getElementById('modal-updater').classList.contains('hidden')");
      await cdp.evalJS("document.getElementById('btn-start-update-label').closest('button').click()");
      await cdp.waitFor("!document.getElementById('update-progress-view').classList.contains('hidden')");
      // 해시 불일치 재시도 실패 후 폴링 루프가 종료되고 프롬프트 화면('다시 시도' 및 에러 안내 박스)으로 복구되는지 검증
      await cdp.waitFor("isUpdateInProgress === false && !document.getElementById('update-prompt-view').classList.contains('hidden')", 20000);
      assert.equal(await cdp.evalJS("document.getElementById('btn-start-update-label').textContent"), '다시 시도');
      assert.equal(await cdp.evalJS("!document.getElementById('update-error-box').classList.contains('hidden') && document.getElementById('update-error-msg').textContent.includes('이전 업데이트 시도가 실패했습니다')"), true);
      await cdp.waitFor("document.getElementById('toast-container').textContent.includes('업데이트 실패')");
    } else if (mode.startsWith('obs-')) {
      await cdp.evalJS("document.getElementById('settings-panel').classList.contains('open') || toggleSettings()");
      await cdp.waitFor("!obsStatusRead");
      const linked = mode === "obs-linked";
      const state = {code:200, path:"C:/fixture/obs-studio", plugin:{supported:true, installed:linked, linked, auto_start:linked}};
      await cdp.evalJS("(() => { const original = apiFetch; apiFetch = (url, options) => url === '/obs-plugin/status' ? Promise.resolve({ok:" + (mode !== "obs-error") + ",json:async()=>" + "(" + JSON.stringify(state) + ")}) : original(url,options); return checkObsScriptStatus(); })()");
      await cdp.waitFor("!obsStatusRead");
      assert.equal(await cdp.evalJS("document.getElementById('toggle-obs-auto-start').disabled"), !linked);
      assert.equal(await cdp.evalJS("document.getElementById('btn-obs-script-action').hidden"), mode !== "obs-install");
      if (mode === "obs-error") assert.equal(await cdp.evalJS("!!currentObsStatus.error"), true);
      if (mode === "obs-install") assert.equal(await cdp.evalJS("document.getElementById('btn-obs-script-action').textContent"), "OBS 플러그인 설치");
      if (!linked) return;
      assert.equal(await cdp.evalJS("document.getElementById('obs-script-status').textContent"), "연결 설정 완료");
      await cdp.evalJS("switchSettingsTab('shortcuts')");
      await cdp.waitFor("!document.querySelector('[data-shortcut=overlay] [data-edit]').disabled");
      const edit = "document.querySelector('[data-shortcut=overlay] [data-edit]')";
      const capture = "document.querySelector('[data-shortcut=overlay] [data-capture]')";
      const keys = "document.querySelector('[data-shortcut=overlay] [data-keys]')";
      const originalAction = await cdp.evalJS(edit + ".textContent");
      await cdp.evalJS(edit + ".click()");
      assert.equal(await cdp.evalJS(edit + ".textContent"), '취소');
      assert.equal(await cdp.evalJS("document.activeElement === " + capture), true);
      assert.equal(await cdp.evalJS("getComputedStyle(" + keys + ").display"), 'none');
      await cdp.evalJS(edit + ".click()");
      assert.equal(await cdp.evalJS(edit + ".textContent"), originalAction);
      assert.equal(await cdp.evalJS(capture + ".hidden"), true);
      await cdp.evalJS("(() => { const original = apiFetch; window.savedTestShortcuts = []; apiFetch = (url, options) => { if (url !== '/overlay-shortcut' || options?.method !== 'PUT') return original(url, options); const shortcut = JSON.parse(options.body); window.savedTestShortcuts.push(shortcut); return Promise.resolve({ok:true,json:async()=>shortcut}); }; })()");
      const emitKey = (type, init) => cdp.evalJS(capture + ".dispatchEvent(new KeyboardEvent(" + JSON.stringify(type) + ", " + JSON.stringify({bubbles:true,cancelable:true,...init}) + "))");
      for (const key of [{key:'F8',code:'F8',keyCode:119},{key:'Escape',code:'Escape',keyCode:27}]) {
        await cdp.evalJS(edit + ".click()");
        const before = await cdp.evalJS('window.savedTestShortcuts.length');
        await emitKey('keydown', key);
        assert.equal(await cdp.evalJS('window.savedTestShortcuts.length'), before);
        assert.equal(await cdp.evalJS(capture + '.hidden'), false);
        await emitKey('keyup', key);
        await cdp.waitFor(capture + '.hidden');
        assert.equal(await cdp.evalJS('window.savedTestShortcuts.at(-1).key'), key.keyCode);
      }
      await cdp.evalJS(edit + ".click()");
      await emitKey('keydown', {key:'Tab',code:'Tab',keyCode:9,ctrlKey:true,shiftKey:true});
      assert.equal(await cdp.evalJS('window.savedTestShortcuts.length'), 2);
      await emitKey('keyup', {key:'Shift',code:'ShiftLeft',keyCode:16,ctrlKey:true});
      await cdp.waitFor(capture + '.hidden');
      assert.equal(await cdp.evalJS('window.savedTestShortcuts.at(-1).label'), 'Ctrl + Shift + TAB');
    } else if (mode === 'main-dock-features') {
      // Wait for logged-in bootstrap + loaded broadcast settings + categories
      await cdp.waitFor("typeof userChannelId === 'string' && userChannelId === 'chan-e2e-1'");
      await cdp.waitFor("document.getElementById('live-title').value === '테스트 방송 제목'");

      // 1. Header right controls (theme + menu) 1-line layout + 36px height + channel party chip & 16:9 preview
      const checkToolbar = async (label) => {
        const res = await cdp.evalJS('(() => {' +
          'const hdr = document.getElementById("main-header-row");' +
          'const ids = ["header-btn-theme", "btn-menu-drawer"];' +
          'const els = ids.map(id => document.getElementById(id));' +
          'const wrapRect = hdr.getBoundingClientRect();' +
          'const rects = els.map(el => { const r = el.getBoundingClientRect(); return { id: el.id, top: r.top, bottom: r.bottom, left: r.left, right: r.right, height: r.height }; });' +
          'const zoom = parseFloat(getComputedStyle(document.body).zoom) || 1;' +
          'const optRect = document.querySelector(".stream-opt-inline").getBoundingClientRect();' +
          'const chip = document.getElementById("channel-party-chip");' +
          'return { zoom, wrapRect: { left: wrapRect.left, right: wrapRect.right }, rects, optRect: { height: optRect.height, right: optRect.right }, chipHidden: chip.classList.contains("hidden"), chipText: chip.textContent.trim() };' +
        '})()');
        const tops = res.rects.map(r => r.top);
        const heights = res.rects.map(r => r.height);
        const expectedH = 36 * res.zoom;
        assert(Math.max(...tops) - Math.min(...tops) <= 2, label + ' header controls must stay on 1 row: ' + JSON.stringify(res.rects));
        assert(Math.max(...heights) - Math.min(...heights) <= 1, label + ' header controls must have identical height: ' + JSON.stringify(res.rects));
        for (const r of res.rects) {
          assert(Math.abs(r.height - expectedH) <= 1.5, label + ' control ' + r.id + ' height expected ~' + expectedH + ', got ' + r.height);
          assert(r.right <= res.wrapRect.right + 1, label + ' control ' + r.id + ' overflows right edge');
        }
        assert(res.optRect.right <= res.wrapRect.right + 1, label + ' inline stream options overflow right edge');
        return res;
      };
      const defRes = await checkToolbar('default');
      assert.equal(defRes.chipHidden, true, 'party chip must be hidden when not participating');
      await cdp.evalJS("updatePartyToolbarButtonUI({ participating: true, memberCount: 3, members: [{ channelName: '호스트' }, { channelName: '게스트1' }, { channelName: '게스트2' }] })");
      const activeRes = await checkToolbar('party-active');
      assert.equal(activeRes.chipHidden, false, 'party chip must be visible when participating');
      const avatarCount = await cdp.evalJS("document.querySelectorAll('#channel-party-chip .party-avatar-stack-item').length");
      assert.equal(avatarCount, 3, 'party chip must render 3 overlapping member avatars, got ' + avatarCount);

      // 1b. Thumbnail opens directly in the editor and closes back to the main dock.
      assert.equal(await cdp.evalJS("Boolean(document.getElementById('btn-thumbnail'))"), true);
      await cdp.evalJS("(() => { const c = document.createElement('canvas'); c.width = 160; c.height = 90; c.toBlob(b => loadThumbnailFile(new File([b], 'fixture.png', { type: 'image/png' }))); })()");
      await cdp.waitFor("!document.getElementById('modal-thumbnail').classList.contains('hidden') && document.getElementById('thumb-crop-img').complete");
      const thumbRect = await cdp.evalJS("(() => { const r = document.getElementById('thumb-crop-box').getBoundingClientRect(); return { width: r.width, height: r.height }; })()");
      assert(thumbRect.width > 0 && Math.abs((thumbRect.width / thumbRect.height) - (16 / 9)) <= 0.15, 'thumbnail crop should start at 16:9');
      const cropStart = await cdp.evalJS("onCropZoomSliderChange(2); document.getElementById('thumb-crop-box').focus(); cropPanX");
      await cdp.send('Input.dispatchKeyEvent', { type:'keyDown', key:'ArrowRight', code:'ArrowRight', windowsVirtualKeyCode:39 });
      assert.equal(await cdp.evalJS("cropPanX"), cropStart + 1, 'keyboard pan must move image by one pixel');
      await cdp.evalJS("document.querySelector('#modal-thumbnail .thumbnail-editor-header button').click()");
      await cdp.waitFor("document.getElementById('modal-thumbnail').classList.contains('hidden') && !document.getElementById('broadcast-card-main').classList.contains('hidden')");

      // 2. Replay 3-way picker: SVG icon check, AUTO selection + is-dirty, Escape close
      const replayManualHasSvg = await cdp.evalJS("Boolean(document.querySelector('#popover-replay-menu [data-replay=\"MANUAL\"] svg')) && !document.querySelector('#popover-replay-menu [data-replay=\"MANUAL\"]').textContent.includes('👀')");
      assert(replayManualHasSvg, 'MANUAL option must render SVG icon');
      await cdp.evalJS("document.getElementById('btn-opt-replay').click()");
      await cdp.waitFor("!document.getElementById('popover-replay-menu').classList.contains('hidden')");
      await cdp.evalJS("selectReplayPublishType('AUTO')");
      assert.equal(await cdp.evalJS("document.getElementById('btn-opt-replay').classList.contains('is-on')"), true);
      assert.equal(await cdp.evalJS("document.getElementById('btn-opt-replay').classList.contains('is-dirty')"), true);

      await cdp.evalJS("document.getElementById('btn-opt-replay').click()");
      await cdp.waitFor("!document.getElementById('popover-replay-menu').classList.contains('hidden')");
      await cdp.send('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
      await cdp.waitFor("document.getElementById('popover-replay-menu').classList.contains('hidden')");

      // 3. MyPage modal opaque card, gauge bar width > 0, non-italic unit spans, Esc close
      await cdp.evalJS("openMyPageModal()");
      await cdp.waitFor("!document.getElementById('modal-mypage').classList.contains('hidden') && document.querySelectorAll('.mp-goal progress').length >= 3");
      const mypageCheck = await cdp.evalJS('(() => {' +
        'const card = document.getElementById("mypage-modal-card");' +
        'const fill = document.querySelector(".mp-goal progress");' +
        'const badge = document.querySelector("#mypage-grade");' +
        'const units = Array.from(document.querySelectorAll(".mp-metrics small")).filter(el => el.textContent === "명" || el.textContent === "시간");' +
        'return {' +
          'cardBg: getComputedStyle(card).backgroundColor,' +
          'fillW: fill.getBoundingClientRect().width * fill.position,' +
          'badgeText: badge ? badge.textContent : "",' +
          'unitFontStyle: units.length > 0 ? getComputedStyle(units[0]).fontStyle : "none"' +
        '};' +
      '})()');
      assert(!mypageCheck.cardBg.startsWith('rgba(0, 0, 0, 0)') && mypageCheck.cardBg !== 'transparent', 'MyPage card must be opaque: ' + mypageCheck.cardBg);
      assert(mypageCheck.fillW > 0, 'MyPage gauge bar fill must have positive width');
      assert(mypageCheck.badgeText.includes('루키'), 'MyPage grade badge must show 루키');
      assert.equal(mypageCheck.unitFontStyle, 'normal', 'MyPage KPI unit must not be italic');
      await cdp.send('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
      await cdp.waitFor("document.getElementById('modal-mypage').classList.contains('hidden')");

      // 4. Toast max 1 cap in live DOM
      await cdp.evalJS("showToast('T1','info','1'); showToast('T2','info','2'); showToast('T3','info','3');");
      assert.equal(await cdp.evalJS("document.querySelectorAll('#toast-container .toast').length"), 1, 'toast container must hold at most 1 toast');

      // 5. Thumbnail modal updates with newer server thumbnail without error
      await cdp.evalJS("currentLiveSetting.defaultThumbnailImageUrl = null; openThumbnailModal();");
      await cdp.waitFor("!document.getElementById('modal-thumbnail').classList.contains('hidden')");
      await cdp.waitFor("currentLiveSetting.defaultThumbnailImageUrl === 'https://img.example/thumb.png'");
      await cdp.send('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
      await cdp.waitFor("document.getElementById('modal-thumbnail').classList.contains('hidden')");

      // 6. Overlay settings manager loads clickable capture-toggle and '광고 자동 미루기'
      await cdp.evalJS("toggleUrlsPanel('layers')");
      await cdp.waitFor("document.getElementById('urls-panel').classList.contains('open')");
      await cdp.waitFor("document.querySelectorAll('#layers .capture-toggle').length >= 1");
      assert.equal(await cdp.evalJS("document.getElementById('urls-panel').textContent.includes('광고 자동 미루기')"), true);
      await cdp.evalJS("document.querySelector('#add').click(); document.querySelector('[data-add-type=browser]').click()");
      await cdp.waitFor("document.querySelector('#overlay-editor').open");
      for (const [url, expected] of [
        ['https://chzzk.naver.com/live/demo/chat', true],
        ['https://CHZZK.NAVER.COM/live/demo//chat/?theme=light', true],
        ['https://chzzk.naver.com/live/demo/%63hat#top', true],
        ['https://chzzk.naver.com/live/demo/other/../chat', true],
        ['https://chzzk.naver.com:443/live/demo/chat', false],
        ['https://chzzk.naver.com/live/demo', false],
        ['https://example.invalid/widget', false],
      ]) {
        const visible = await cdp.evalJS("(() => { const input=document.querySelector('#url-field input');input.value="+JSON.stringify(url)+"; input.dispatchEvent(new Event('input'));return !!document.querySelector('#login-help').getClientRects().length;})()");
        assert.equal(visible, expected, 'login visibility: ' + url);
      }
      await cdp.evalJS("document.getElementById('cancel').click()");
      await cdp.waitFor("!document.querySelector('#overlay-editor').open");
      await cdp.send('Input.dispatchKeyEvent', { type: 'keyDown', key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 });
      await cdp.waitFor("!document.getElementById('urls-panel').classList.contains('open')");

      await cdp.send('Emulation.setDeviceMetricsOverride', { width: 426, height: 420, deviceScaleFactor: 1, mobile: false });
      await cdp.evalJS("(() => {const p=document.getElementById('category-dropdown'); p.innerHTML=Array.from({length:20},(_,i)=>'<div class=category-item>카테고리 '+i+'</div>').join(''); p.style.display='block';})()");
      await cdp.waitFor("document.getElementById('category-dropdown').style.getPropertyValue('--dock-popover-height') !== ''");
      const popoverBounds = await cdp.evalJS("(() => {const r=document.getElementById('category-dropdown').getBoundingClientRect();return {top:r.top,bottom:r.bottom,height:innerHeight};})()");
      assert(popoverBounds.top >= 0 && popoverBounds.bottom <= popoverBounds.height, 'category dropdown must fit a short dock: '+JSON.stringify(popoverBounds));
      await cdp.evalJS("document.getElementById('category-dropdown').style.display='none'");
      await cdp.send('Emulation.setDeviceMetricsOverride', { width: 426, height: 700, deviceScaleFactor: 1, mobile: false });

      await cdp.evalJS("document.getElementById('btn-preset-manage').focus(); openPresetLoadModal()");
      await cdp.waitFor("!document.getElementById('modal-preset-load').classList.contains('hidden')");
      assert.equal(await cdp.evalJS("document.activeElement.id"), 'input-save-new-name');
      for (let i = 0; i < 5; i++) {
        await cdp.send('Input.dispatchKeyEvent', { type:'keyDown', key:'Tab', code:'Tab', windowsVirtualKeyCode:9 });
        assert(await cdp.evalJS("document.getElementById('modal-preset-load').contains(document.activeElement)"), 'Tab must stay inside presets');
      }
      await cdp.send('Emulation.setDeviceMetricsOverride', {width:320,height:300,deviceScaleFactor:1,mobile:false});
      for (const scale of [1, 1.5]) {
        await cdp.evalJS("setFontScale("+scale+",false)");
        await cdp.evalJS("new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))");
        const modalBounds = await cdp.evalJS("(() => {const r=document.querySelector('#modal-preset-load > div').getBoundingClientRect();return {top:r.top,left:r.left,right:r.right,bottom:r.bottom,w:innerWidth,h:innerHeight};})()");
        assert(modalBounds.top >= 0 && modalBounds.left >= 0 && modalBounds.right <= modalBounds.w && modalBounds.bottom <= modalBounds.h, 'preset modal must fit a small dock at '+(scale*100)+'%: '+JSON.stringify(modalBounds));
      }
      await cdp.evalJS("document.getElementById('btn-open-donation-board').style.display='inline-flex'");
      const boardPosition = await cdp.evalJS("(() => {const b=document.getElementById('btn-open-donation-board'),t=document.getElementById('thumbnail-toolbar-wrap'),r=b.getBoundingClientRect();return {sameGroup:b.parentElement===t.parentElement,underSelect:r.top>=document.getElementById('select-watch-party').getBoundingClientRect().bottom,left:r.left,right:r.right,width:innerWidth};})()");
      assert(boardPosition.sameGroup && boardPosition.underSelect && boardPosition.left >= 0 && boardPosition.right <= boardPosition.width, 'board action must share the thumbnail group and fit below the selector: '+JSON.stringify(boardPosition));
      await cdp.evalJS("document.getElementById('btn-open-donation-board').style.display='none'");
      assert.equal(await cdp.evalJS("closePresetLoadModal(); document.activeElement.id"), 'btn-preset-manage');
      await cdp.evalJS("const badge=document.getElementById('badge-drops-toggle'); badge.classList.remove('hidden'); badge.scrollIntoView({block:'center'}); const tip=document.getElementById('drops-reward-tooltip'); tip.classList.remove('!hidden'); tip.style.display='flex'; document.getElementById('drops-tooltip-rewards').textContent='드롭스 보상 정보 '.repeat(100); tip.dispatchEvent(new PointerEvent('pointerover',{bubbles:true}))");
      await cdp.waitFor("(() => {const tip=document.getElementById('drops-reward-tooltip'),r=tip.getBoundingClientRect();return tip.style.getPropertyValue('--dock-popover-width') && r.width>0 && r.top>=0 && r.left>=0 && r.right<=innerWidth && r.bottom<=innerHeight;})()");
      const dropsBounds = await cdp.evalJS("(() => {const r=document.getElementById('drops-reward-tooltip').getBoundingClientRect();return {top:r.top,left:r.left,right:r.right,bottom:r.bottom,w:innerWidth,h:innerHeight};})()");
      assert(dropsBounds.top >= 0 && dropsBounds.left >= 0 && dropsBounds.right <= dropsBounds.w && dropsBounds.bottom <= dropsBounds.h, 'drops popover must fit a small dock: '+JSON.stringify(dropsBounds));
      await cdp.evalJS("document.getElementById('drops-reward-tooltip').style.display=''; document.getElementById('badge-drops-toggle').classList.add('hidden')");
      await cdp.evalJS("closePresetLoadModal(); setFontScale(1.2,false)");
      await cdp.send('Emulation.setDeviceMetricsOverride', {width:426,height:700,deviceScaleFactor:1,mobile:false});

      // Two independent browser pages share draft values, navigation, and non-confirmation modal state.
      // Both docks need animation frames while synchronizing scroll positions.
      const target = await cdp.send('Target.createTarget', {url:'about:blank', newWindow:true});
      const peer = await connectPage(port, target.targetId);
      await peer.send('Page.navigate', {url:baseUrl});
      await peer.waitFor("typeof broadcastSettingsLoaded !== 'undefined' && broadcastSettingsLoaded && typeof applyDockUI === 'function'");
      for (const page of [cdp,peer]) await page.evalJS("availableWatchParties=[{watchPartyNo:7,watchPartyTitle:'테스트 같이보기',contentType:'LIVE',selectable:true,watchPartyType:'RS',membershipBenefitType:'MEMBER_ONLY'}];lastWatchPartyRefreshMs=Date.now();renderWatchPartyOptions(availableWatchParties)");
      await cdp.evalJS("document.getElementById('watch-party-trigger').click()");
      await peer.waitFor("!document.getElementById('watch-party-list').classList.contains('hidden')");
      assert.equal(await peer.evalJS("document.getElementById('watch-party-list').textContent.includes('네이버 멤버십')"),true);
      await cdp.evalJS("document.querySelector('#watch-party-list [data-value=\"7\"]').dispatchEvent(new PointerEvent('pointerenter'))");
      await peer.waitFor("document.querySelector('#watch-party-list [data-value=\"7\"]').classList.contains('is-hover')");
      await peer.evalJS("document.getElementById('watch-party-trigger').click()");
      await cdp.waitFor("document.getElementById('watch-party-list').classList.contains('hidden')");
      await cdp.evalJS("selectCategory('ETC','talk','talk',null); document.dispatchEvent(new Event('click')); ");
      await peer.waitFor("document.getElementById('category-id').value === 'talk'");
      await cdp.evalJS("saveCategoryFavorites([{category_type:'ETC',category_id:'talk',category_name:'talk'}])");
      await peer.waitFor("isCategoryFavorite('talk')");
      await peer.evalJS("saveCategoryFavorites([])");
      await cdp.waitFor("!isCategoryFavorite('talk')");
      await cdp.evalJS("window.testSaveCalls=0; window.realSaveBroadcast=chzzkApi.saveBroadcast; chzzkApi.saveBroadcast=(...args)=>{window.testSaveCalls++; return window.realSaveBroadcast(...args)}; document.getElementById('btn-save').click()");
      await peer.waitFor("savedBroadcastBaseline.categoryId === 'talk'");
      await cdp.waitFor("!document.getElementById('btn-save').disabled");
      assert.equal(await cdp.evalJS("window.testSaveCalls"), 1, 'mirrored Apply must save once');
      assert.equal(await peer.evalJS("document.getElementById('category-search').value"), 'talk');
      await cdp.evalJS("chzzkApi.saveBroadcast=window.realSaveBroadcast");
      await cdp.evalJS("document.getElementById('btn-preset-manage').click()");
      await peer.waitFor("!document.getElementById('modal-preset-load').classList.contains('hidden')");
      await peer.evalJS("closePresetLoadModal(); document.dispatchEvent(new Event('click'))");
      await cdp.waitFor("document.getElementById('modal-preset-load').classList.contains('hidden')");
      // The two docks share navigation but the notice and its action stay in the initiating dock.
      await cdp.evalJS("toggleSettings(); switchSettingsTab('shortcuts'); window.testConfirmed=0; showNoticeModal({title:'창별 확인', checkboxLabel:'기억하기', onConfirm:checked=>{window.testConfirmed+=checked?1:100}}); document.dispatchEvent(new Event('click'))");
      await peer.waitFor("document.getElementById('settings-panel').classList.contains('open') && !document.getElementById('tab-content-shortcuts').classList.contains('hidden')");
      assert.equal(await peer.evalJS("document.getElementById('modal-custom-confirm').classList.contains('hidden')"), true, 'peer must not display the owner notice');
      assert.equal(await cdp.evalJS("window.testConfirmed"), 0, 'navigation sync must not confirm the notice');
      await cdp.waitFor("!document.getElementById('modal-custom-confirm').classList.contains('hidden') && !!document.getElementById('confirm-modal-checkbox')");
      await cdp.evalJS("document.getElementById('confirm-modal-checkbox').click(); document.getElementById('confirm-modal-buttons').firstElementChild.click()");
      await cdp.waitFor("window.testConfirmed === 1 && document.getElementById('modal-custom-confirm').classList.contains('hidden')");
      await cdp.evalJS("switchSettingsTab('general'); document.dispatchEvent(new Event('click'))");
      await peer.waitFor("!document.getElementById('tab-content-general').classList.contains('hidden')");
      await peer.evalJS("toggleSettings(); document.dispatchEvent(new Event('click'))");
      await cdp.waitFor("!document.getElementById('settings-panel').classList.contains('open')");
      await cdp.evalJS("toggleRemotePanel(); switchRemoteTab('mission'); document.dispatchEvent(new Event('click'))");
      await peer.waitFor("activeRemoteTab === 'mission' && document.getElementById('remote-panel').classList.contains('open')");
      await peer.evalJS("toggleRemotePanel(); document.dispatchEvent(new Event('click'))");
      await cdp.waitFor("!document.getElementById('remote-panel').classList.contains('open')");
      for (const page of [cdp,peer]) await page.evalJS("localStorage.setItem(partyStudioNoticeKey, '1')");
      await cdp.evalJS("document.getElementById('btn-party-panel').click()");
      await peer.waitFor("document.getElementById('party-panel').classList.contains('open')");
      await peer.evalJS("document.querySelector('#party-step-choose button').click()");
      await cdp.waitFor("!document.getElementById('party-step-create').classList.contains('hidden')");
      await peer.evalJS("document.getElementById('btn-close-party-panel').click()");
      await cdp.waitFor("!document.getElementById('party-panel').classList.contains('open') && !document.getElementById('menu-drawer').classList.contains('open')");
      for (const page of [cdp,peer]) {
        assert.equal(await page.evalJS("document.visibilityState"), "visible");
        await page.evalJS("(() => {const box=document.createElement('div');box.id='sync-scroll-probe';box.style.cssText='height:100px;overflow:auto';const content=document.createElement('div');content.style.height='1200px';box.append(content);document.body.append(box)})()");
      }
      await cdp.evalJS("window.scrollFinished=false; let step=0; window.scrollProbeTimer=setInterval(()=>{document.getElementById('sync-scroll-probe').scrollTop=++step*25;if(step===20){clearInterval(window.scrollProbeTimer);window.scrollFinished=true}},30)");
      await peer.waitFor("document.getElementById('sync-scroll-probe').scrollTop > 20");
      assert.equal(await cdp.evalJS("window.scrollFinished"),false,'peer scroll must move while source is still scrolling');
      await cdp.waitFor("window.scrollFinished");
      await peer.waitFor("Math.abs(document.getElementById('sync-scroll-probe').scrollTop-500)<2");
      await peer.evalJS("document.getElementById('sync-scroll-probe').dispatchEvent(new WheelEvent('wheel',{bubbles:true}));document.getElementById('sync-scroll-probe').scrollTop=0");
      await cdp.waitFor("document.getElementById('sync-scroll-probe').scrollTop<2");
      for (const page of [cdp,peer]) await page.evalJS("document.getElementById('sync-scroll-probe').remove()");
      await cdp.send('Target.closeTarget', {targetId:target.targetId});
      peer.ws.close();

      // Preserve typing while the Apply request and its own event are in flight.
      await cdp.evalJS("updateSavedBroadcastBaseline(); window.testOldSave = chzzkApi.saveBroadcast; chzzkApi.saveBroadcast = (payload, id) => new Promise(resolve => { window.testPayload = payload; window.testRequestId = id; window.testResolveSave = resolve; }); document.getElementById('live-title').value = '보낸 제목'; document.getElementById('live-title').dispatchEvent(new Event('input')); document.getElementById('btn-save').click();");
      await cdp.waitFor("typeof window.testResolveSave === 'function'");
      await cdp.evalJS("document.getElementById('live-title').value = '요청 후 수정'; document.getElementById('live-title').dispatchEvent(new Event('input')); syncBroadcastFromDock({...window.testPayload, _dockRequestId: window.testRequestId}); window.testResolveSave({ok: true, json: async () => ({})});");
      await cdp.waitFor("!document.getElementById('btn-save').disabled");
      assert.equal(await cdp.evalJS("document.getElementById('live-title').value"), '요청 후 수정');
      assert.equal(await cdp.evalJS("document.getElementById('live-title').classList.contains('border-dirty')"), true);
      await cdp.evalJS("chzzkApi.saveBroadcast = window.testOldSave; syncBroadcastFromDock({defaultLiveTitle: '다른 독 제목', paidPromotion: true});");
      assert.equal(await cdp.evalJS("document.getElementById('live-title').value"), '요청 후 수정');
      assert.equal(await cdp.evalJS("document.getElementById('toggle-paid-promotion').checked"), true);

      // Fever UI uses the actual local backend and a synthetic upstream account.
      await cdp.evalJS("(()=>{const m=document.getElementById('modal-custom-confirm'),t=document.getElementById('confirm-modal-title');if(!m.classList.contains('hidden')&&t.textContent.includes('리모컨 베타 기능 안내'))document.querySelector('#confirm-modal-buttons button').click()})()");
      await cdp.waitFor("document.getElementById('modal-custom-confirm').classList.contains('hidden')");
      await cdp.waitFor("document.getElementById('fever-status').dataset.state === 'RUNNING'");
      assert(await cdp.evalJS("!document.getElementById('fever-level').hidden && document.getElementById('fever-level').textContent.includes('3') && !document.getElementById('fever-countdown').hidden"));
      await cdp.evalJS("document.getElementById('btn-menu-drawer').click();document.getElementById('menu-item-donations').click()");
      await cdp.waitFor("document.getElementById('btn-dsetting-fever')?.getBoundingClientRect().width > 0");
      const feverRowParity = await cdp.evalJS("(()=>{const f=document.getElementById('btn-dsetting-fever'),c=document.getElementById('btn-dsetting-chat'),r=f.parentElement,rr=c.parentElement,cs=getComputedStyle;const same=(a,b,keys)=>keys.every(k=>cs(a)[k]===cs(b)[k]);return r.className===rr.className && f.className===c.className && r.parentElement===rr.parentElement && !r.querySelector('input,[role=switch],label.toggle-switch,.toggle-slider') && same(r,rr,['display','alignItems','gap','paddingLeft','paddingRight']) && same(f,c,['display','alignItems','gap','padding','borderRadius']) && same(f.querySelector('.donation-icon'),c.querySelector('.donation-icon'),['width','height','borderRadius']) && f.querySelector('.donation-next').getBoundingClientRect().width===c.querySelector('.donation-next').getBoundingClientRect().width})()");
      assert.equal(feverRowParity,true,'Fever uses existing donation row UI with no switch');
      async function captureFever(name) {
        const dir=process.env.CHZZK_E2E_FEVER_CAPTURE_DIR;
        if(!dir)return;
        await new Promise(resolve=>setTimeout(resolve,500));
        const png=await cdp.send('Page.captureScreenshot',{format:'png'});
        require('node:fs').writeFileSync(require('node:path').join(dir,name), Buffer.from(png.data,'base64'));
      }
      await captureFever('fever-donation-row.png');
      await cdp.evalJS("document.getElementById('btn-dsetting-fever').click()");
      await cdp.waitFor("!document.getElementById('modal-dsetting-fever').classList.contains('hidden')");
      await cdp.waitFor("document.getElementById('fever-threshold').value === '10' && !document.getElementById('fever-threshold').disabled && document.getElementById('fever-config').textContent.includes('채팅 후원에 설정된 최소 후원 금액이 적용됩니다.')");
      await captureFever('fever-settings.png');
      assert(await cdp.evalJS("(()=>{const t=document.getElementById('fever-threshold'),c=document.getElementById('fever-cooltime');return t.tagName==='SELECT'&&c.tagName==='SELECT'&&[...t.options].filter(o=>o.value).length===24&&[...c.options].filter(o=>o.value).length===8&&document.getElementById('fever-setting-apply').disabled})()"));
      await cdp.evalJS("(()=>{const c=document.getElementById('fever-cooltime');c.value='9';c.dispatchEvent(new Event('change',{bubbles:true}));document.getElementById('fever-setting-apply').click()})()");
      assert(await cdp.evalJS("document.getElementById('fever-setting-apply').disabled"));
      await cdp.evalJS("(()=>{const t=document.getElementById('fever-threshold'),c=document.getElementById('fever-cooltime');t.value='12';c.value='8';t.dispatchEvent(new Event('change',{bubbles:true}));c.dispatchEvent(new Event('change',{bubbles:true}));document.getElementById('fever-setting-apply').click()})()");
      await cdp.waitFor("document.getElementById('fever-threshold').value==='12' && document.getElementById('fever-cooltime').value==='8' && !document.getElementById('fever-threshold').disabled && document.getElementById('fever-setting-apply').disabled");
      assert(await cdp.evalJS("!document.getElementById('fever-alert-panel') && !!document.getElementById('fever-chat-link')"));
      await cdp.waitFor("document.getElementById('toggle-sub-alert').closest('.donation-list-row').hidden && getComputedStyle(document.getElementById('toggle-sub-alert').closest('.donation-list-row')).display==='none'");
      assert(await cdp.evalJS("!document.querySelector('#donation-menu-failures [data-retry=subscription]')"));
      await cdp.evalJS("document.querySelector('#modal-dsetting-fever .x').click()");
      await cdp.waitFor("document.getElementById('modal-dsetting-fever').classList.contains('hidden')");
      await cdp.evalJS("document.getElementById('close-quick-donation').click(); closeMenuDrawer(); openMenuFeature('remote'); document.getElementById('btn-remote-vol-open').click()");
      await cdp.waitFor("document.getElementById('remote-fever-volume').value==='45' && !document.getElementById('remote-fever-volume').disabled");
      await cdp.evalJS("(()=>{const e=document.getElementById('remote-fever-volume');e.value='27';e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));})()");
      await cdp.waitFor("document.getElementById('remote-fever-volume-label').textContent==='27%' && !document.getElementById('remote-fever-volume').disabled");
      await cdp.evalJS("closeRemoteVolumeDrawer(); closeToolPanel('remote-panel',toggleRemotePanel);closeMenuDrawer()");
    } else if (mode === 'expect-timeout-without-v2') {
      await cdp.waitFor("!document.getElementById('modal-updater').classList.contains('hidden')");
      await cdp.evalJS("document.getElementById('btn-start-update-label').closest('button').click()");
      await cdp.waitFor("!document.getElementById('update-progress-view').classList.contains('hidden')");
      const seenPct = await cdp.waitFor("(() => { const pct = parseInt(document.getElementById('update-percent-text').textContent, 10); return pct > 0 ? pct : 0; })()");
      assert(seenPct > 0, 'expected download percent > 0');
      let reloaded = false;
      const offLoad = cdp.on('Page.loadEventFired', () => { reloaded = true; });
      console.log('DRIVER_READY_FOR_RESTART');
      await new Promise(r => setTimeout(r, 2500));
      offLoad();
      assert.equal(reloaded, false, 'browser must not reload when v2 never starts');
      assert.equal(await cdp.evalJS("document.getElementById('label-update-status')?.textContent.trim() || ''"), 'v0.6.3-rc3');
      assert.equal(await cdp.evalJS("isUpdateInProgress"), true, 'updater should still be waiting for v2 restart');
    } else {
      throw new Error('Unknown E2E mode: ' + mode);
    }

    if (mode === 'main-dock-features') {
      assert.equal(runtimeErrors.length, 0, 'unexpected runtime exceptions: ' + runtimeErrors.join('; '));
    }
    console.log('E2E_PASS:' + mode);
  } finally {
    try { proc.kill(); } catch {}
  }
})().catch(err => {
  console.error(err);
  process.exit(1);
});
`

func newLocalReleaseServer(t *testing.T, payload []byte, digest string, corrupt, advanceVersion bool) *httptest.Server {
	t.Helper()
	var announced atomic.Bool
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest", "/releases":
			version := "v9.9.9"
			if r.URL.Path == "/releases" {
				version = "v9.9.10-rc1"
			}
			if advanceVersion && !announced.Swap(true) {
				version = "v9.9.8"
			}
			w.Header().Set("Content-Type", "application/json")
			release := map[string]any{
				"tag_name": version,
				"name":     version,
				"html_url": srv.URL + "/notes",
				"assets": []map[string]any{
					{
						"name":                 "chzzk-dock-setup.exe",
						"size":                 len(payload),
						"digest":               digest,
						"browser_download_url": "https://github.com/MK0522/chzzk-dock/releases/download/" + version + "/chzzk-dock-setup.exe",
					},
				},
			}
			if r.URL.Path == "/releases" {
				release["prerelease"] = true
				_ = json.NewEncoder(w).Encode([]map[string]any{release})
			} else {
				_ = json.NewEncoder(w).Encode(release)
			}
		case "/download":
			if corrupt {
				w.Header().Set("Content-Length", strconv.Itoa(len("bad")))
				_, _ = w.Write([]byte("bad"))
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			flusher, _ := w.(http.Flusher)
			chunk := len(payload) / 3
			if chunk < 1 {
				chunk = len(payload)
			}
			for off := 0; off < len(payload); off += chunk {
				end := off + chunk
				if end > len(payload) {
					end = len(payload)
				}
				_, _ = w.Write(payload[off:end])
				if flusher != nil {
					flusher.Flush()
				}
				time.Sleep(160 * time.Millisecond)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	return srv
}

func newStubChzzkServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"content":{"loggedIn":false}}`))
	}))
}

func runBrowserDriver(t *testing.T, browserBin, driverPath, mode, baseURL string, onRestartReady func()) {
	t.Helper()
	profileDir := t.TempDir()
	cmd := exec.Command("node", driverPath, browserBin, profileDir, mode, baseURL)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	doneCh := make(chan error, 1)
	go func() {
		buf := make([]byte, 4096)
		var acc string
		notifiedRestart := false
		for {
			n, rErr := stdout.Read(buf)
			if n > 0 {
				acc += string(buf[:n])
				if !notifiedRestart && strings.Contains(acc, "DRIVER_READY_FOR_RESTART") && onRestartReady != nil {
					notifiedRestart = true
					go onRestartReady()
				}
			}
			if rErr != nil {
				break
			}
		}
		doneCh <- cmd.Wait()
	}()

	select {
	case waitErr := <-doneCh:
		if waitErr != nil {
			t.Fatalf("browser E2E mode %q failed: %v", mode, waitErr)
		}
	case <-time.After(45 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("browser E2E mode %q timed out", mode)
	}
}

func TestRealBrowserE2EFlows(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node not installed")
		}
		t.Skip("node not installed")
	}
	browserBin := findBrowserBinary(t)
	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	driverPath := filepath.Join(t.TempDir(), "e2e-driver.cjs")
	if err := os.WriteFile(driverPath, []byte(e2eDriverJS), 0644); err != nil {
		t.Fatal(err)
	}

	mockExe, mockDigest := buildMockInstallerExe(t, testBin)
	stubChzzk := newStubChzzkServer(t)
	defer stubChzzk.Close()

	runUpdateE2E := func(t *testing.T, mode string, startV2 bool) {
		t.Helper()
		port := reserveLocalPort(t)
		localAppData := t.TempDir()
		tempDir := t.TempDir()

		relSrv := newLocalReleaseServer(t, mockExe, mockDigest, false, mode == "update-foreground")
		defer relSrv.Close()

		v1 := startE2EDockServer(t, testBin, port, "v0.6.3-rc3", localAppData, tempDir, relSrv.URL+"/releases/latest", stubChzzk.URL)
		var v2Mu sync.Mutex
		var v2 *exec.Cmd
		var aborted atomic.Bool
		var restartStarted atomic.Bool
		restartDone := make(chan struct{})
		defer func() {
			aborted.Store(true)
			if v1.Process != nil {
				_ = v1.Process.Kill()
			}
			if restartStarted.Load() {
				select {
				case <-restartDone:
				case <-time.After(3 * time.Second):
				}
			}
			v2Mu.Lock()
			if v2 != nil && v2.Process != nil {
				_ = v2.Process.Kill()
			}
			v2Mu.Unlock()
		}()

		runBrowserDriver(t, browserBin, driverPath, mode, fmt.Sprintf("http://127.0.0.1:%d/", port), func() {
			restartStarted.Store(true)
			defer close(restartDone)
			_ = v1.Wait()
			if aborted.Load() {
				return
			}
			// 실제 설치 시간을 모사해 서버 오프라인 구간을 500ms 이상 유지
			time.Sleep(550 * time.Millisecond)
			if startV2 && !aborted.Load() {
				started := startE2EDockServer(t, testBin, port, "v9.9.9", localAppData, tempDir, relSrv.URL+"/releases/latest", stubChzzk.URL)
				v2Mu.Lock()
				v2 = started
				v2Mu.Unlock()
			}
		})
	}

	t.Run("foreground update auto-reloads browser without 0% revert", func(t *testing.T) {
		runUpdateE2E(t, "update-foreground", true)
	})

	t.Run("background update keeps watching and auto-reloads browser", func(t *testing.T) {
		runUpdateE2E(t, "update-background", true)
	})

	t.Run("failure detection: no reload when v2 never starts", func(t *testing.T) {
		runUpdateE2E(t, "expect-timeout-without-v2", false)
	})

	t.Run("channel change refreshes peer prompt and rejects stale approval", func(t *testing.T) {
		port := reserveLocalPort(t)
		rel := newLocalReleaseServer(t, mockExe, mockDigest, false, false)
		defer rel.Close()
		srv := startE2EDockServer(t, testBin, port, "v0.6.3-rc3", t.TempDir(), t.TempDir(), rel.URL+"/releases/latest", stubChzzk.URL)
		defer srv.Process.Kill()
		runBrowserDriver(t, browserBin, driverPath, "update-channel-peer", fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	})

	t.Run("corrupted download stops polling loop and restores prompt", func(t *testing.T) {
		port := reserveLocalPort(t)
		localAppData := t.TempDir()
		tempDir := t.TempDir()

		relSrv := newLocalReleaseServer(t, mockExe, mockDigest, true, false)
		defer relSrv.Close()

		v1 := startE2EDockServer(t, testBin, port, "v0.6.3-rc3", localAppData, tempDir, relSrv.URL+"/releases/latest", stubChzzk.URL)
		defer func() {
			if v1.Process != nil {
				_ = v1.Process.Kill()
			}
		}()

		runBrowserDriver(t, browserBin, driverPath, "update-corrupt-error", fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	})

	for _, mode := range []string{"obs-linked", "obs-install", "obs-error", "settings-recovery"} {
		t.Run(mode, func(t *testing.T) {
			port := reserveLocalPort(t)
			srv := startE2EDockServer(t, testBin, port, "v9.9.9", t.TempDir(), t.TempDir(), "", stubChzzk.URL)
			defer srv.Process.Kill()
			runBrowserDriver(t, browserBin, driverPath, mode, fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
		})
	}
	t.Run("main dock toolbar 1-line layout, MyPage, replay picker, and toast cap", func(t *testing.T) {
		port := reserveLocalPort(t)
		localAppData := t.TempDir()
		tempDir := t.TempDir()

		_ = os.MkdirAll(filepath.Join(localAppData, "ChzzkObsDock"), 0755)
		_ = os.WriteFile(filepath.Join(localAppData, "ChzzkObsDock", "settings.json"), []byte(`{"http_port":8081,"auto_check_update":false}`), 0644)

		t.Setenv("LOCALAPPDATA", localAppData)
		t.Setenv("CHZZK_E2E_LOGIN", "1")

		var liveSetting atomic.Value
		liveSetting.Store(`{"defaultLiveTitle":"테스트 방송 제목","category":{"categoryType":"GAME","categoryId":"League_of_Legends","categoryValue":"리그 오브 레전드"},"tags":["테스트"],"adult":false,"clipActive":true,"paidPromotion":false,"krOnlyViewing":false,"replayPublishType":"MANUAL","defaultThumbnailImageUrl":"https://img.example/thumb.png"}`)
		var feverVol atomic.Int32
		feverVol.Store(45)
		var feverSettingWrites, feverVolumeWrites, subscriptionReads atomic.Int32
		stubRich := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.Contains(r.URL.Path, "/nng_main/v1/user/getUserStatus"):
				_, _ = w.Write([]byte(`{"content":{"loggedIn":true,"userIdHash":"chan-e2e-1","nickname":"이이투테스터","profileImageUrl":""}}`))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/live-setting/normal":
				if r.Method == http.MethodPut {
					var setting map[string]any
					if err := json.NewDecoder(r.Body).Decode(&setting); err != nil {
						t.Error(err)
						return
					}
					setting["category"] = map[string]any{"categoryId": setting["liveCategory"], "categoryType": setting["categoryType"], "categoryValue": setting["liveCategory"]}
					data, _ := json.Marshal(setting)
					liveSetting.Store(string(data))
				}
				_, _ = fmt.Fprintf(w, `{"content":%s}`, liveSetting.Load().(string))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/live-setting/chat":
				_, _ = w.Write([]byte(`{"content":{"chatAvailableGroup":"ALL","minFollowerMinute":0,"allowSubscriberInFollowerMode":true}}`))
			case r.URL.Path == "/service/v1/channels/chan-e2e-1":
				_, _ = w.Write([]byte(`{"content":{"channelId":"chan-e2e-1","channelName":"Synthetic","subscriptionAvailability":false}}`))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/donations/setting":
				_, _ = w.Write([]byte(`{"content":{"chatDonationActive":true,"videoDonationActive":false,"missionDonationActive":false}}`))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/donations/subscription-alert-setting":
				subscriptionReads.Add(1)
				w.WriteHeader(403)
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/fevertime/setting":
				if r.Method == http.MethodPut {
					var v map[string]int
					_ = json.NewDecoder(r.Body).Decode(&v)
					if !reflect.DeepEqual(v, map[string]int{"threshold": 12, "cooltimeHours": 8}) {
						t.Errorf("unexpected fever setting body: %v", v)
					}
					feverSettingWrites.Add(1)
					_, _ = w.Write([]byte(`{"code":200}`))
					return
				}
				_, _ = w.Write([]byte(`{"code":200,"content":{"threshold":10,"cooltimeHours":1}}`))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/fevertime/section":
				_, _ = w.Write([]byte(`{"code":200,"content":{"status":"RUNNING","remainingDurationMilli":600000,"nextLevel":3,"collectedCheeseAmount":1500,"collectedSubscriptionAmount":2,"channelBestLevel":4}}`))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/donations/chat-setting":
				_, _ = w.Write([]byte(`{"code":200,"content":{"chatMinCurrencyPayAmount":1000}}`))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/donations/fevertime-alert-setting":
				if r.Method == http.MethodPatch {
					var v map[string]int
					_ = json.NewDecoder(r.Body).Decode(&v)
					if len(v) != 1 || (v["alertVolume"] != 27) {
						t.Errorf("unexpected fever alert patch: %v", v)
					}
					feverVol.Store(int32(v["alertVolume"]))
					feverVolumeWrites.Add(1)
					_, _ = w.Write([]byte(`{"code":200}`))
					return
				}
				_, _ = fmt.Fprintf(w, `{"code":200,"content":{"activationAlertActive":true,"levelAchievedAlertActive":false,"bestLevelAlertActive":true,"alertVolume":%d,"activationAlertSoundUrl":"https://ssl.pstatic.net/static/nng/glive/audio/test.mp3"}}`, feverVol.Load())
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/profile-summary":
				_, _ = w.Write([]byte(`{"content":{"subscriberCount":2,"followerCount":13,"totalLiveDurationSeconds":50400}}`))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/monetization/init":
				_, _ = w.Write([]byte(`{"content":{"streamerCurrentGrade":"GRADE_3","isTwoFactorAuthenticationEnabled":true,"cpAvailable":true,"streamerAgreement":{"agreedDate":"2024-05-06T00:00:00"}}}`))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/pro-contract/qualification/metrics":
				_, _ = w.Write([]byte(`{"content":{"streamerCurrentGrade":"GRADE_3","numberOfFollowers":13,"numberOfViewers":89,"minutesOfLiveStreamingTime":720,"isTwoFactorAuthenticationEnabled":true,"isCpAvailable":true}}`))
			case r.URL.Path == "/manage/v1/channels/chan-e2e-1/streamer/grade/history":
				_, _ = w.Write([]byte(`{"content":{"streamerCenterGradeHistoryResponseList":[{"grade":"GRADE_3","gradeName":"루키","isAvailableToEarnProfit":true,"createdDate":"2024-05-06T12:00:00"}]}}`))
			default:
				_, _ = w.Write([]byte(`{"code":200,"content":{"status":"CLOSE","concurrentUserCount":0,"watchParties":[],"campaignList":[]}}`))
			}
		}))
		defer stubRich.Close()

		srv := startE2EDockServer(t, testBin, port, "v0.7.3-rc4", localAppData, tempDir, "", stubRich.URL)
		defer func() {
			if srv.Process != nil {
				_ = srv.Process.Kill()
			}
		}()

		runBrowserDriver(t, browserBin, driverPath, "main-dock-features", fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
		if subscriptionReads.Load() != 0 {
			t.Fatalf("rookie subscription request count=%d", subscriptionReads.Load())
		}
		if feverSettingWrites.Load() != 1 || feverVolumeWrites.Load() != 1 {
			t.Fatalf("unexpected fever writes: %d/%d", feverSettingWrites.Load(), feverVolumeWrites.Load())
		}
	})
}

func TestE2EPartyDonationDistributionFlow(t *testing.T) {
	browserBin := findBrowserBinary(t)
	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is required for CDP browser driver")
		}
		t.Skip("node is required for CDP browser driver")
	}

	channelID := "chan_e2e_party_0001"
	localAppData := t.TempDir()
	_ = os.MkdirAll(filepath.Join(localAppData, "ChzzkObsDock"), 0755)
	_ = os.WriteFile(filepath.Join(localAppData, "ChzzkObsDock", "settings.json"), []byte(`{"http_port":8081,"auto_check_update":false}`), 0644)

	t.Setenv("LOCALAPPDATA", localAppData)

	var donationState atomic.Value
	donationState.Store("IN_PROGRESS")
	var finishCalls atomic.Int32
	var confirmCalls atomic.Int32
	var confirmedOrder atomic.Value
	confirmedOrder.Store("")

	stubChzzk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.Contains(p, "/nng_main/v1/user/getUserStatus"):
			_, _ = fmt.Fprintf(w, `{"content":{"loggedIn":true,"userIdHash":%q,"nickname":"미끼 떵판","profileImageUrl":""}}`, channelID)
		case p == "/manage/v1/channels/"+channelID+"/live-setting/normal":
			_, _ = w.Write([]byte(`{"content":{"defaultLiveTitle":"E2E 테스트 방송","tags":[],"adult":false,"clipActive":true,"paidPromotion":false,"krOnlyViewing":false,"replayPublishType":"MANUAL"}}`))
		case p == "/manage/v1/channels/"+channelID+"/live-setting/chat":
			_, _ = w.Write([]byte(`{"content":{"chatAvailableGroup":"ALL","minFollowerMinute":0,"allowSubscriberInFollowerMode":true}}`))
		case p == "/manage/v1/channels/"+channelID+"/party":
			_, _ = fmt.Fprintf(w, `{"code":200,"content":{"participating":true,"info":{"partyNo":77,"partyName":"내전 테스트","status":"PLAYING","isHost":true,"memberCount":4,"host":{"partyMemberNo":101,"type":"HOST","channelId":%q,"channelName":"미끼 떵판","channelImageUrl":""},"guests":[{"partyMemberNo":102,"type":"GUEST","channelId":"guest_e2e_00000002","channelName":"김철수","channelImageUrl":""},{"partyMemberNo":103,"type":"GUEST","channelId":"guest_e2e_00000003","channelName":"이영희","channelImageUrl":""},{"partyMemberNo":104,"type":"GUEST","channelId":"guest_e2e_00000004","channelName":"박지성","channelImageUrl":""}]}}}`, channelID)
		case p == "/manage/v1/channels/"+channelID+"/parties/77/invitation/token":
			_, _ = w.Write([]byte(`{"code":200,"content":{"token":"e2e-demo-token"}}`))
		case p == "/manage/v1/channels/"+channelID+"/parties/77/donation/available-members":
			_, _ = fmt.Fprintf(w, `{"code":200,"content":{"availablePartyMemberList":[{"partyMemberNo":101,"type":"HOST","channelId":%q,"channelName":"미끼 떵판"},{"partyMemberNo":102,"type":"GUEST","channelId":"guest_e2e_00000002","channelName":"김철수"},{"partyMemberNo":103,"type":"GUEST","channelId":"guest_e2e_00000003","channelName":"이영희"},{"partyMemberNo":104,"type":"GUEST","channelId":"guest_e2e_00000004","channelName":"박지성"}]}}`, channelID)
		case p == "/manage/v1/channels/"+channelID+"/parties/77/donation/status":
			st := donationState.Load().(string)
			_, _ = fmt.Fprintf(w, `{"code":200,"content":{"partyNo":77,"partyDonationSettingNo":501,"donationDisplayStatus":%q,"mode":"SOLO_PLAY","distributionMode":"FREE"}}`, st)
		case p == "/manage/v1/channels/"+channelID+"/parties/77/donation/setting":
			_, _ = w.Write([]byte(`{"code":200,"content":{"partyDonationSettingNo":501,"totalDonationAmount":150000,"minAmount":1000,"minMessageAmount":1000,"hostRewardRate":10}}`))
		case r.Method == http.MethodPost && p == "/manage/v1/channels/"+channelID+"/parties/77/donation/finish":
			finishCalls.Add(1)
			donationState.Store("DISTRIBUTION_REQUIRED")
			_, _ = w.Write([]byte(`{"code":200,"content":{"previousDonationDisplayStatus":"IN_PROGRESS","partyDonationSettingNo":501}}`))
		case p == "/manage/v1/channels/"+channelID+"/parties/77/party-donation/distribution":
			_, _ = w.Write([]byte(`{"code":200,"content":{"partyDonationSettingNo":501,"totalDonationAmount":150000,"hostRewardAmount":15000,"distributionInfoList":[{"partyDonationDistributionNo":801,"rank":1,"rankName":"1등","distributionAmount":81000},{"partyDonationDistributionNo":802,"rank":2,"rankName":"2등","distributionAmount":40500},{"partyDonationDistributionNo":803,"rank":3,"rankName":"3등","distributionAmount":13500}]}}`))
		case p == "/manage/v1/channels/"+channelID+"/parties/77/donation/participants":
			_, _ = fmt.Fprintf(w, `{"code":200,"content":{"participantList":[{"partyDonationParticipantNo":101,"channelId":%q,"channelName":"미끼 떵판"},{"partyDonationParticipantNo":102,"channelId":"guest_e2e_00000002","channelName":"김철수"},{"partyDonationParticipantNo":103,"channelId":"guest_e2e_00000003","channelName":"이영희"},{"partyDonationParticipantNo":104,"channelId":"guest_e2e_00000004","channelName":"박지성"}]}}`, channelID)
		case r.Method == http.MethodPost && p == "/manage/v1/channels/"+channelID+"/party-donation/distribution/solo-play/confirm":
			var body struct {
				Allocations []struct {
					No   int64 `json:"partyDonationParticipantNo"`
					Rank int   `json:"rank"`
				} `json:"allocations"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			rawAlloc, _ := json.Marshal(body.Allocations)
			confirmedOrder.Store(string(rawAlloc))
			confirmCalls.Add(1)
			donationState.Store("DISTRIBUTION_CONFIRMED")
			_, _ = w.Write([]byte(`{"code":200,"content":{}}`))
		case p == "/manage/v1/channels/"+channelID+"/parties/77/party-donation/distribution/result":
			_, _ = fmt.Fprintf(w, `{"code":200,"content":{"totalAmount":150000,"hostRewardAmount":15000,"soloPlayResult":{"participantList":[{"partyDonationParticipantNo":101,"channelId":%q,"channelName":"미끼 떵판","distributedAmount":81000,"rank":1},{"partyDonationParticipantNo":102,"channelId":"guest_e2e_00000002","channelName":"김철수","distributedAmount":40500,"rank":2},{"partyDonationParticipantNo":103,"channelId":"guest_e2e_00000003","channelName":"이영희","distributedAmount":13500,"rank":3}]},"teamPlayResult":{"teamResultList":[]}}}`, channelID)
		default:
			_, _ = w.Write([]byte(`{"code":200,"content":{"status":"CLOSE","concurrentUserCount":0,"watchParties":[],"campaignList":[]}}`))
		}
	}))
	defer stubChzzk.Close()

	srv := app.NewServer(app.ServerConfig{
		Resources:           os.DirFS("../.."),
		ChzzkAPIBaseURL:     stubChzzk.URL,
		NaverGameAPIBaseURL: stubChzzk.URL,
		HTTPClient:          stubChzzk.Client(),
	})
	t.Cleanup(srv.Close)
	seedTestSessions(t, srv, core.SessionToken{NidAut: "e2e-aut", NidSes: "e2e-ses"})
	srv.SetCachedActiveChannelId(channelID)

	dockSrv := httptest.NewServer(srv.Handler())
	defer dockSrv.Close()
	srv.SetPort(dockSrv.Listener.Addr().(*net.TCPAddr).Port)

	driverPath := filepath.Join(t.TempDir(), "party-dist-e2e.cjs")
	driverScript := `
const { spawn } = require('node:child_process');
const assert = require('node:assert/strict');
const [,, browserBin, userDataDir, baseUrl] = process.argv;

function launch() {
  return new Promise((resolve, reject) => {
    const proc = spawn(browserBin, [
      '--headless=new', '--disable-gpu', '--no-first-run', '--no-default-browser-check',
      '--window-size=320,680', '--remote-debugging-port=0', '--user-data-dir=' + userDataDir, 'about:blank'
    ], { stdio: ['ignore', 'ignore', 'pipe'] });
    let stderr = '';
    const timer = setTimeout(() => { proc.kill(); reject(new Error('timeout: ' + stderr)); }, 10000);
    proc.stderr.on('data', d => {
      stderr += d.toString();
      const m = stderr.match(/DevTools listening on (ws:\/\/127\.0\.0\.1:(\d+)\/[^\r\n]+)/);
      if (m) { clearTimeout(timer); resolve({ proc, port: Number(m[2]) }); }
    });
  });
}

(async () => {
  const { proc, port } = await launch();
  let ws;
  try {
    const pages = await (await fetch('http://127.0.0.1:' + port + '/json/list')).json();
    const page = pages.find(p => p.type === 'page') || pages[0];
    ws = new WebSocket(page.webSocketDebuggerUrl);
    await new Promise((res, rej) => { ws.addEventListener('open', res, { once: true }); ws.addEventListener('error', rej, { once: true }); });
    let id = 0;
    const inflight = new Map();
    const pageErrors = [];
    ws.addEventListener('message', ev => {
      const msg = JSON.parse(ev.data);
      if (msg.id && inflight.has(msg.id)) {
        const { res, rej } = inflight.get(msg.id);
        inflight.delete(msg.id);
        if (msg.error) rej(new Error(msg.error.message));
        else res(msg.result);
      } else if (msg.method === 'Runtime.exceptionThrown') {
        pageErrors.push(msg.params?.exceptionDetails?.text || 'exception');
      }
    });
    const send = (method, params = {}) => new Promise((res, rej) => {
      const mid = ++id;
      inflight.set(mid, { res, rej });
      ws.send(JSON.stringify({ id: mid, method, params }));
    });
    const evalJS = async expr => {
      const r = await send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true });
      if (r.exceptionDetails) throw new Error(r.exceptionDetails.text + ': ' + (r.exceptionDetails.exception?.description || ''));
      return r.result?.value;
    };
    const waitFor = async (expr, timeoutMs = 6000) => {
      const start = Date.now();
      while (Date.now() - start < timeoutMs) {
        if (await evalJS(expr)) return;
        await new Promise(r => setTimeout(r, 80));
      }
      const diag = await evalJS("JSON.stringify({ modalOpen: document.getElementById('party-donation-distribute-modal')?.open, modalBody: document.getElementById('party-dist-body')?.textContent?.slice(0,200), liveReview: document.getElementById('party-donation-live-review')?.textContent?.slice(0,200), toast: document.getElementById('toast-container')?.textContent?.slice(0,200), confirmHidden: document.getElementById('modal-custom-confirm')?.classList.contains('hidden') })");
      throw new Error('Timeout waiting for: ' + expr + ' | diag=' + diag);
    };

    await send('Page.enable');
    await send('Runtime.enable');
    await send('Emulation.setDeviceMetricsOverride', { width: 320, height: 680, deviceScaleFactor: 1, mobile: false });
    await send('Page.navigate', { url: baseUrl });

    // 1. Wait for main dock auth & party chip
    await waitFor("typeof userChannelId === 'string' && userChannelId.length > 0 && !!document.getElementById('btn-party-panel')");
    await evalJS("document.getElementById('btn-party-panel').click()");
    await waitFor("document.getElementById('party-panel').classList.contains('open') && !document.getElementById('party-stack').hidden");

    await evalJS("document.querySelector('.party-studio-notice-ack')?.click()");
    await waitFor("!!document.querySelector('.party-live-card-btn.is-end') && document.querySelector('.party-live-card-amount')?.textContent.includes('150,000')");

    // 2. The party title stays visible; the roster expands below the donation card.
    await evalJS("document.getElementById('party-stack').click()");
    await waitFor("!document.getElementById('party-roster-list').hidden");
    const rosterCheck = await evalJS("(() => { const stack = document.getElementById('party-stack').getBoundingClientRect(); const list = document.getElementById('party-roster-list'); const listRect = list.getBoundingClientRect(); const pos = getComputedStyle(list).position; const liveRect = document.getElementById('party-donation-live').getBoundingClientRect(); const controlsEl = document.getElementById('party-host-controls'); return { pos, belowStack: listRect.top >= stack.bottom - 2, liveAboveRoster: liveRect.height > 0 && stack.top >= liveRect.bottom - 2, titleHidden: !document.getElementById('party-active-name').offsetWidth, editHidden: !document.getElementById('btn-party-name-edit').offsetWidth, controlsHidden: controlsEl.hidden || controlsEl.classList.contains('hidden'), titleText: document.getElementById('party-active-name').textContent.trim() }; })()");
    assert.equal(rosterCheck.pos, 'static', 'party-roster-list must expand inline (position: static)');
    assert.equal(rosterCheck.belowStack, true, 'party-roster-list must expand downward below #party-stack');
    assert.equal(rosterCheck.liveAboveRoster, true, 'the donation card must sit above the roster');
    assert.equal(rosterCheck.titleHidden, false, 'the party name must be visible while donation is active');
    assert.equal(rosterCheck.editHidden, true, 'party name editing must be hidden while donation is active');
    assert.equal(rosterCheck.controlsHidden, true, '#party-host-controls must be hidden while donation is active');
    assert.ok(rosterCheck.titleText.length > 0, '#party-active-name must show party name');
    await evalJS("document.getElementById('party-stack').click()");

    // 3. Wait for unified live donation card (150,000 치즈 + 후원 종료)
    await waitFor("!!document.querySelector('.party-live-card-btn.is-end') && document.querySelector('.party-live-card-amount')?.textContent.includes('150,000')");

    // 4. Click 후원 종료 -> confirm modal -> auto-open distribution dialog
    await evalJS("document.querySelector('.party-live-card-btn.is-end').click()");
    await waitFor("!document.getElementById('modal-custom-confirm').classList.contains('hidden')");
    await evalJS("document.getElementById('confirm-modal-buttons').lastElementChild.click()");

    // 5. Wait for distribution modal to open with 4 unassigned chips & 3 slots
    await waitFor("document.getElementById('party-donation-distribute-modal').open && document.querySelectorAll('.party-dist-pool .party-dist-chip').length === 4 && document.querySelectorAll('.party-dist-slot-card').length === 3");

    // 6. Click 3 chips to assign 1등, 2등, 3등
    for (let i = 0; i < 3; i++) {
      if (i === 0) await evalJS("document.querySelector('.party-dist-pool .party-dist-chip').dispatchEvent(new KeyboardEvent('keydown', {key:'Enter', bubbles:true}))");
      else await evalJS("document.querySelector('.party-dist-pool .party-dist-chip').click()");
      await new Promise(r => setTimeout(r, 40));
    }
    await waitFor("document.querySelectorAll('.party-dist-slot-drop.is-filled').length === 3 && !document.querySelector('.party-dist-footer .party-primary-button').disabled");

    // 7. Click 분배 확정하기 -> verify centered confirm overlay inside <dialog> is visible
    await evalJS("document.querySelector('.party-dist-footer .party-primary-button').click()");
    await waitFor("!document.getElementById('party-dist-confirm-overlay').classList.contains('hidden')");
    const overlayRect = await evalJS("document.querySelector('.party-dist-confirm-card').getBoundingClientRect().height");
    assert(overlayRect > 80, 'confirm overlay card must be visibly rendered on top of dialog');

    // 8. Click 확정하기 -> wait for done screen with single 확인 button
    await evalJS("document.getElementById('party-dist-confirm-ok').click()");
    await waitFor("document.getElementById('party-dist-title').textContent.includes('완료') && document.querySelectorAll('#party-dist-footer button').length === 1 && document.querySelector('#party-dist-footer button').textContent === '확인'");

    // 9. Click 확인 -> modal closes, no past-result banner, host controls return & 파티 후원 설정 is enabled
    await evalJS("document.querySelector('#party-dist-footer button').click()");
    await waitFor("!document.getElementById('party-donation-distribute-modal').open");
    const afterClose = await evalJS("(() => { const controlsEl = document.getElementById('party-host-controls'); return { liveHidden: document.getElementById('party-donation-live').hidden, editHidden: !document.getElementById('btn-party-name-edit').offsetWidth, controlsHidden: controlsEl.hidden || controlsEl.classList.contains('hidden'), renamePrimary: document.getElementById('btn-party-rename').classList.contains('party-primary-button'), copyReissue: document.querySelector('#party-host-controls [data-on-click=\"click:copy-party-invite\"]').classList.contains('party-reissue-button'), triggerDisabled: document.getElementById('party-draft-trigger').disabled, actionsHidden: document.getElementById('party-donation-actions').classList.contains('hidden') }; })()");
    assert.equal(afterClose.liveHidden, true, 'no leftover past-result banner after confirmation');
    assert.equal(afterClose.editHidden, false, 'party name editing must return after confirmation');
    assert.equal(afterClose.controlsHidden, false, '#party-host-controls must be visible again after confirmation');
    assert.equal(afterClose.renamePrimary, true, '#btn-party-rename must keep the primary save action tone');
    assert.equal(afterClose.copyReissue, true, 'copy button must share .party-reissue-button dark-mode tone');
    assert.equal(afterClose.actionsHidden, false, '파티 후원 설정 must be visible again after confirmation');
    assert.equal(afterClose.triggerDisabled, false, '파티 후원 설정 must be enabled to start a new donation');

    await waitFor("document.getElementById('party-last-result').offsetWidth > 0");
    await evalJS("document.getElementById('party-last-result').click()");
    await waitFor("document.getElementById('party-donation-distribute-modal').open && document.querySelectorAll('.party-dist-receipt-row').length === 3 && document.querySelectorAll('#party-dist-footer button').length === 1");
    await evalJS("document.querySelector('#party-dist-footer button').click()");

    // 10. Open draft modal -> verify toggle style, invalid outer box, lock badge, and Step 4 without start-confirm
    await evalJS("document.getElementById('party-draft-trigger').click()");
    await waitFor("document.getElementById('party-donation-draft').open && !document.getElementById('party-draft-next').disabled");
    await evalJS("document.getElementById('party-draft-next').click()");
    await waitFor("!document.getElementById('party-draft-page-2').hidden");
    const step2Check = await evalJS("(() => { const sw = document.querySelector('#party-panel .toggle-switch'); const sl = document.querySelector('#party-panel .toggle-slider'); const fee = document.getElementById('party-draft-fee'); const feeState = document.getElementById('party-draft-fee-state'); const feeRate = document.getElementById('party-draft-fee-rate'); return { swHeight: parseFloat(getComputedStyle(sw).height), swWidth: parseFloat(getComputedStyle(sw).width), slBorderTop: parseFloat(getComputedStyle(sl).borderTopWidth), feeChecked: fee.checked, feeState: feeState.textContent.trim(), feeRateHidden: feeRate.hidden }; })()");
    assert.ok(Math.abs(step2Check.swHeight - 20) < 0.5, 'party fee toggle must match settings 20px switch height, got ' + step2Check.swHeight);
    assert.ok(Math.abs(step2Check.swWidth - 36) < 0.5, 'party fee toggle must match settings 36px switch width, got ' + step2Check.swWidth);
    assert.equal(step2Check.slBorderTop, 0, 'party fee toggle slider must match borderless settings slider');
    assert.equal(step2Check.feeChecked, false, 'host fee default must be Off');
    assert.equal(step2Check.feeState, 'Off', 'host fee state label must default to Off');
    assert.equal(step2Check.feeRateHidden, true, 'host fee rate badge must be hidden when Off');

    await evalJS("document.getElementById('party-draft-tab-custom').click()");
    await evalJS("document.getElementById('party-draft-next').click()");
    await waitFor("!!document.querySelector('#party-draft-rates .party-rank-title-field input[aria-invalid=\"true\"]')");
    const invalidCheck = await evalJS("(() => { const inp = document.querySelector('#party-draft-rates .party-rank-title-field input[aria-invalid=\"true\"]'); const box = inp.closest('.party-rank-title-field'); const cnt = box.querySelector('.party-rank-title-count'); return { inpBorder: parseFloat(getComputedStyle(inp).borderTopWidth), boxBorder: parseFloat(getComputedStyle(box).borderTopWidth), sameBox: box.contains(inp) && !!cnt && box.contains(cnt), countText: cnt?.textContent }; })()");
    assert.equal(invalidCheck.sameBox, true, '0/10 counter and input must live in the same outer field wrapper');
    assert.equal(invalidCheck.countText, '0/10', 'empty rank title must show 0/10 counter inside wrapper');
    assert.equal(invalidCheck.inpBorder, 0, 'invalid state must not draw a separate inner border on <input>');
    assert.ok(invalidCheck.boxBorder > 0, 'invalid state border must wrap outer .party-rank-title-field, got ' + invalidCheck.boxBorder);

    await evalJS("document.getElementById('party-draft-tab-equal').click()");
    await evalJS("document.getElementById('party-draft-next').click()");
    await waitFor("!document.getElementById('party-draft-page-3').hidden");
    const step3Check = await evalJS("(() => { const badge = document.querySelector('.party-amount-row--message .party-amount-lock-badge'); const msg = document.getElementById('party-draft-message'); return { hasBadgeSvg: !!badge?.querySelector('svg'), badgeVisible: !!badge && getComputedStyle(badge).display !== 'none', msgDisabled: msg.disabled }; })()");
    assert.equal(step3Check.hasBadgeSvg, true, 'locked message amount row must show SVG lock badge');
    assert.equal(step3Check.badgeVisible, true, 'lock badge must be visible when linked checkbox is active');
    assert.equal(step3Check.msgDisabled, true, 'message amount input must be disabled when linked');

    await evalJS("document.getElementById('party-draft-next').click()");
    await waitFor("!document.getElementById('party-draft-page-4').hidden");
    const step4Check = await evalJS("(() => { const sub = document.getElementById('party-draft-submit'); return { hasStartConfirm: !!document.getElementById('party-draft-start-confirm'), submitHidden: sub.hidden, submitDisabled: sub.disabled }; })()");
    assert.equal(step4Check.hasStartConfirm, false, 'secondary start confirmation prompt must be removed');
    assert.equal(step4Check.submitHidden, false, '파티 후원 시작하기 submit button must be visible on step 4');
    assert.equal(step4Check.submitDisabled, false, '파티 후원 시작하기 submit button must be enabled on step 4');
    await evalJS("document.getElementById('party-draft-close').click()");
    await waitFor("!document.getElementById('party-donation-draft').open");

    assert.equal(pageErrors.length, 0, 'unexpected page errors: ' + pageErrors.join('; '));
    console.log('E2E_PARTY_DIST_PASS');
  } finally {
    try { ws?.close(); } catch {}
    proc.kill();
  }
})().catch(err => { console.error(err); process.exit(1); });
`
	if err := os.WriteFile(driverPath, []byte(driverScript), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("node", driverPath, browserBin, t.TempDir(), dockSrv.URL+"/")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("party donation E2E failed: %v\noutput:\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "E2E_PARTY_DIST_PASS") {
		t.Fatalf("missing E2E_PARTY_DIST_PASS in output:\n%s", string(out))
	}
	if finishCalls.Load() != 1 || confirmCalls.Load() != 1 {
		t.Fatalf("expected 1 finish and 1 confirm API call, got finish=%d confirm=%d", finishCalls.Load(), confirmCalls.Load())
	}
	t.Logf("Allocations received by mock API: %s", confirmedOrder.Load().(string))
}
