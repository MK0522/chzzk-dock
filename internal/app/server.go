//go:build windows

package app

import (
	"bytes"
	"chzzk-dock/internal/obs"
	"chzzk-dock/internal/streamdeck"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"chzzk-dock/internal/core"
	"chzzk-dock/internal/party"
)

const (
	defaultChzzkAPIBaseURL     = "https://api.chzzk.naver.com"
	defaultNaverGameAPIBaseURL = "https://comm-api.game.naver.com"
)

// ServerConfig configures an isolated CHZZK OBS Dock HTTP server instance.
type ServerConfig struct {
	Resources           fs.FS
	AppVersion          string
	Port                int
	IsFallbackPort      bool
	PortFallbackReason  string
	ChzzkAPIBaseURL     string
	NaverGameAPIBaseURL string
	HTTPClient          *http.Client
	OnUpdateShutdown    func()
	OpenBrowser         func(string)
	NewLoginCommand     func(string) *exec.Cmd
	RestartExecutor     func() error
	LaunchAdHudPreview  func() error
}

type collabPartyState struct {
	sync.Mutex
	id            string
	rev           uint64
	until         time.Time
	good          core.CollabRoster
	refreshing    bool
	cancelRefresh context.CancelFunc
}

type dockUIStateStore struct {
	sync.Mutex
	Sequence uint64
	Latest   []byte
}

type toolWebviewRegistry struct {
	sync.Mutex
	inputs map[io.WriteCloser]toolWebviewChild
}

type remoteFeedState struct {
	sync.Mutex
	clients int
	stop    func()
}

type portChangeState struct {
	sync.Mutex
	restarting bool
}

type collabViewState struct {
	settings *core.CollabSettings
	roster   core.CollabRoster
	view     core.PublicCollabView
}

// Server owns all mutable runtime state for a dock HTTP server instance.
type Server struct {
	// Embedded resources & version metadata
	embeddedUI             fs.FS
	embeddedHTML           []byte
	embeddedOverlayManager []byte
	embeddedStatsHTML      []byte
	embeddedMiniHTML       []byte
	embeddedAppIcon        []byte
	embeddedAppIconPNG     []byte
	appVersion             string
	appVersionLoadErr      error
	serverInstanceID       string
	renderedHTMLOnce       sync.Once
	renderedHTML           []byte

	// Network & upstream endpoints
	port                atomic.Int64
	isFallbackPort      bool
	portFallbackReason  string
	chzzkAPIBaseURL     string
	naverGameAPIBaseURL string
	httpClient          *http.Client

	// Account, auth & login webview
	dockAccountMu             sync.RWMutex
	activeChannelIDLock       sync.RWMutex
	cachedActiveChannelID     string
	cachedAccountRevision     uint64
	subscriptionAvailable     *bool
	subscriptionGrade         string
	webviewLock               sync.Mutex
	webviewProcess            *exec.Cmd
	webviewWaitCh             chan struct{}
	lastLoginCompleted        bool
	lastLoginError            string
	newLoginCommand           func(string) *exec.Cmd
	sessionRefreshMu          sync.Mutex
	lastSessionRefreshAttempt time.Time
	lastSessionRefreshRev     uint64
	lastSessionRefreshAut     string

	// Broadcast, chat policy, categories & live status
	broadcastSettingsMu                sync.Mutex
	broadcastSettingsEpoch             string
	broadcastSettingsSequence          uint64
	broadcastSettingsRevision          string
	broadcastSettingsAccountGeneration uint64
	policyWriteMu                      sync.Mutex
	policyWriteSequence                uint64
	chatRuleMu                         sync.Mutex
	feverSectionMu                     sync.Mutex
	feverSectionCache                  feverSectionSnapshot
	catStatsMu                         sync.RWMutex
	catStatsCache                      map[string]categoryStatEntry
	displayLiveStatusReads             core.LiveStatusReadGroup[CleanLiveStatus]

	// Settings, SSE & Dock UI
	dockEventsMu           sync.Mutex
	dockEventSubs          map[chan dockEvent]bool
	dockSettingsPatchMu    sync.Mutex
	dockUIState            dockUIStateStore
	portChange             portChangeState
	obsConnectIntroSnoozed atomic.Bool

	// Child windows & overlay state
	toolWebviews       toolWebviewRegistry
	toolWindowCommand  sync.Mutex
	overlayChanges     sync.Mutex
	launchAdHudPreview func() error

	// Collab chat state
	collabSettingsMu      sync.Mutex
	collabSettingsCache   core.CollabSettingsSnapshotCache
	collabPreviewSettings *collabPreview
	collabViewCache       collabViewState
	collabPartyCache      collabPartyState
	collabRosterNotices   *collabRosterNoticeSignal
	collabViewerHub       *core.CollabViewerHub
	collabViewerNonceOnce sync.Once
	collabViewerNonceVal  string
	collabViewerNonceErr  error

	// Remote feed, history, mission & ad HUD
	remoteFeedHub   remoteFeedState
	remoteHistory   *remoteHistoryBroker
	remoteMissionMu sync.Mutex
	adReminderMu    sync.Mutex
	adReminderCache map[string]adReminderCacheEntry
	adPostponeMu    sync.Mutex
	adMonitor       *AdMonitor

	// OBS, updater, Stream Deck & process lifetime
	obsDiagReads         obsReadGate[obs.ObsWsDiagnosis]
	obsPluginMu          sync.Mutex
	selectedOBSPluginDir atomic.Pointer[string]
	obsStatusReads       obsReadGate[map[string]any]
	obsStatusGeneration  atomic.Uint64
	obsThumbnailCaptures obsThumbnailInbox
	updateShutdownFn     func()
	restartExecutor      func() error
	openBrowserFn        func(string)
	notifyWindowTheme    func(string)
	deckBridge           *streamdeck.DeckBridge
	trayInstance         *core.PureWinTrayIcon
	globalMutexHandle    uintptr
	exitOnce             sync.Once
}

// NewServer creates a Server with isolated mutable state and default upstream config.
func NewServer(cfg ServerConfig) *Server {
	if cfg.Resources == nil {
		panic("app.NewServer: Resources is required")
	}
	now := fmt.Sprintf("%d", time.Now().UnixNano())
	party.Configure(core.AppDataDir, core.LogInfo, core.LogWarn)
	s := &Server{
		serverInstanceID:       now,
		isFallbackPort:         cfg.IsFallbackPort,
		portFallbackReason:     cfg.PortFallbackReason,
		chzzkAPIBaseURL:        cfg.ChzzkAPIBaseURL,
		naverGameAPIBaseURL:    cfg.NaverGameAPIBaseURL,
		httpClient:             cfg.HTTPClient,
		broadcastSettingsEpoch: now,
		catStatsCache:          make(map[string]categoryStatEntry),
		dockEventSubs:          make(map[chan dockEvent]bool),
		toolWebviews:           toolWebviewRegistry{inputs: make(map[io.WriteCloser]toolWebviewChild)},
		collabRosterNotices:    &collabRosterNoticeSignal{wake: make(chan struct{})},
		adReminderCache:        make(map[string]adReminderCacheEntry),
		updateShutdownFn:       cfg.OnUpdateShutdown,
		openBrowserFn:          cfg.OpenBrowser,
		newLoginCommand:        cfg.NewLoginCommand,
		restartExecutor:        cfg.RestartExecutor,
		launchAdHudPreview:     cfg.LaunchAdHudPreview,
	}
	s.broadcastSettingsRevision = now + ":0"
	s.port.Store(int64(cfg.Port))
	if s.chzzkAPIBaseURL == "" {
		s.chzzkAPIBaseURL = defaultChzzkAPIBaseURL
	}
	if s.naverGameAPIBaseURL == "" {
		s.naverGameAPIBaseURL = defaultNaverGameAPIBaseURL
	}
	if s.httpClient == nil {
		s.httpClient = &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: checkChzzkRedirect,
			Transport: &http.Transport{
				MaxIdleConns:        64,
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     90 * time.Second,
			},
		}
	}
	if s.openBrowserFn == nil {
		s.openBrowserFn = core.OpenBrowser
	}
	if s.newLoginCommand == nil {
		s.newLoginCommand = func(exePath string) *exec.Cmd {
			return exec.Command(exePath, "--login")
		}
	}
	if s.restartExecutor == nil {
		s.restartExecutor = startReplacement
	}
	if s.updateShutdownFn == nil {
		s.updateShutdownFn = s.exitApp
	}
	if s.launchAdHudPreview == nil {
		s.launchAdHudPreview = func() error {
			return s.startToolWebview("--chat-overlay", "", "ad-hud", "--preview")
		}
	}

	s.loadResources(cfg.Resources)
	if cfg.AppVersion != "" {
		s.appVersion = cfg.AppVersion
		s.appVersionLoadErr = nil
	}

	s.collabViewerHub = core.NewCollabViewerHubWithPublicLookup(s.collabPublicRoomLookup)
	s.remoteHistory = newRemoteHistoryBroker(s.sendDockEvent)
	s.adMonitor = newAdMonitor(s)
	return s
}

func (s *Server) Handler() http.Handler {
	return s.buildRouter()
}

func (s *Server) Port() int {
	return int(s.port.Load())
}

func (s *Server) SetPort(port int) {
	s.port.Store(int64(port))
}

func (s *Server) AppVersion() string {
	return s.appVersion
}

func (s *Server) Close() {
	if s == nil {
		return
	}
	if s.deckBridge != nil {
		s.deckBridge.Close()
		s.deckBridge = nil
	}
	s.remoteFeedHub.Lock()
	stop := s.remoteFeedHub.stop
	s.remoteFeedHub.stop = nil
	s.remoteFeedHub.clients = 0
	s.remoteFeedHub.Unlock()
	if stop != nil {
		stop()
	}
	s.collabPartyCache.Lock()
	cancelParty := s.collabPartyCache.cancelRefresh
	s.collabPartyCache.cancelRefresh = nil
	s.collabPartyCache.Unlock()
	if cancelParty != nil {
		cancelParty()
	}
}

func (s *Server) getRenderedHTML() []byte {
	s.renderedHTMLOnce.Do(func() {
		page := bytes.ReplaceAll(s.embeddedHTML, []byte("{{APP_VERSION}}"), []byte(s.appVersion))
		page = bytes.ReplaceAll(page, []byte("{{DOCK_INSTANCE}}"), []byte(s.serverInstanceID))
		s.renderedHTML = bytes.ReplaceAll(page, []byte("{{OVERLAY_MANAGER}}"), s.embeddedOverlayManager)
	})
	return s.renderedHTML
}
