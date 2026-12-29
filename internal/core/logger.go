package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxLogEntries      = 1000
	diagnosticLogLimit = 1000
	activeSessionFile  = "session-active.log"
	maxRetainedLogFile = 3
	maxActiveLogBytes  = 5 * 1024 * 1024
)

type LogLevel int

const (
	LevelInfo LogLevel = iota
	LevelWarn
	LevelError
)

func (l LogLevel) String() string {
	switch l {
	case LevelInfo:
		return "INFO"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	default:
		return "INFO"
	}
}

type LogEntry struct {
	Timestamp time.Time
	Level     LogLevel
	Message   string
}

type MemoryLogger struct {
	mu            sync.RWMutex
	entries       []LogEntry
	logRevision   uint64
	hasError      bool
	sessionActive bool
	logDir        string
	activeFile    *os.File
	activeBytes   int64
}

var (
	appLogger = &MemoryLogger{
		entries: make([]LogEntry, 0, MaxLogEntries),
	}
)

// GetLogDir: 영속 오류·크래시 로그가 저장되는 %LOCALAPPDATA%\ChzzkObsDock\logs 경로 반환
func GetLogDir() string {
	return filepath.Join(AppDataDir(), "logs")
}

// Log: 메모리 버퍼 및 활성 세션 캐시 파일에 로그 기록
func (m *MemoryLogger) Log(level LogLevel, format string, args ...interface{}) {
	now := time.Now()
	msg := fmt.Sprintf(format, args...)
	entry := LogEntry{
		Timestamp: now,
		Level:     level,
		Message:   msg,
	}
	timeStr := now.Format("2006-01-02 15:04:05")
	line := fmt.Sprintf("[%s] [%-5s] %s\n", timeStr, level.String(), msg)

	var rolloverEntries []LogEntry
	var rolloverDir string
	var needRollover bool
	var rolloverHasErr bool

	m.mu.Lock()
	if len(m.entries) >= MaxLogEntries {
		needRollover = true
		rolloverHasErr = m.hasError
		rolloverDir = m.logDir
		if rolloverHasErr && rolloverDir != "" {
			rolloverEntries = append([]LogEntry(nil), m.entries...)
		}
	}
	m.mu.Unlock()

	var savedName string
	saveFailed := false
	if needRollover && rolloverHasErr && rolloverDir != "" {
		savedName = saveErrorReport(rolloverDir, rolloverEntries)
		saveFailed = savedName == ""
	}

	var noticeMsg, noticeLine string
	m.mu.Lock()
	if len(m.entries) >= MaxLogEntries {
		clear(m.entries)
		m.entries = m.entries[:0]
		if saveFailed {
			// Keep m.hasError and session-active.log intact so error context is not lost.
			m.hasError = true
			noticeMsg = "[Logger] 오류 로그 별도 저장 실패로 기존 세션 파일을 유지합니다."
		} else {
			m.hasError = false
			rolledFile := false
			if m.logDir != "" && (m.activeFile != nil || m.sessionActive) {
				if m.activeFile != nil {
					_ = m.activeFile.Close()
					m.activeFile = nil
				}
				m.activeBytes = 0
				activePath := filepath.Join(m.logDir, activeSessionFile)
				if f, err := os.OpenFile(activePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600); err == nil {
					m.activeFile = f
					rolledFile = true
					header := fmt.Sprintf("=== CHZZK OBS Dock Session Rolled (%s, %s) ===\n", now.Format("2006-01-02 15:04:05"), currentAppVersion)
					if n, wErr := f.WriteString(header); wErr == nil {
						m.activeBytes += int64(n)
					}
				}
			}
			if savedName != "" {
				noticeMsg = fmt.Sprintf("[Logger] 이전 %d줄 로그에 오류가 있어 별도 저장됨: %s", len(rolloverEntries), savedName)
			} else if rolledFile {
				noticeMsg = fmt.Sprintf("[Logger] 로그 %d줄 초과로 새 로그 작성을 시작합니다 (이전 오류 없음).", MaxLogEntries)
			}
		}
		if noticeMsg != "" {
			noticeLine = fmt.Sprintf("[%s] [%-5s] %s\n", now.Format("2006-01-02 15:04:05"), LevelInfo.String(), noticeMsg)
			m.entries = append(m.entries, LogEntry{Timestamp: now, Level: LevelInfo, Message: noticeMsg})
			m.logRevision++
			if m.activeFile != nil && m.activeBytes < maxActiveLogBytes {
				if n, err := m.activeFile.WriteString(noticeLine); err == nil {
					m.activeBytes += int64(n)
				}
			}
		}
	}

	m.entries = append(m.entries, entry)
	m.logRevision++
	if level == LevelError {
		m.hasError = true
	}
	if m.activeFile != nil && m.activeBytes < maxActiveLogBytes {
		if n, err := m.activeFile.WriteString(line); err == nil {
			m.activeBytes += int64(n)
			if level == LevelError {
				_ = m.activeFile.Sync()
			}
		}
	}
	m.mu.Unlock()

	if noticeLine != "" {
		_, _ = os.Stdout.WriteString(noticeLine)
	}
	_, _ = os.Stdout.WriteString(line)
}

// InitSessionLog: 직전 비정상 종료 캐시(session-active.log)를 감지·보존하고 새 세션 캐시를 엽니다.
func (m *MemoryLogger) InitSessionLog(logDir string) error {
	if logDir == "" {
		logDir = GetLogDir()
	}
	if err := os.MkdirAll(logDir, 0700); err != nil {
		return err
	}

	activePath := filepath.Join(logDir, activeSessionFile)
	var recoveredCrash string

	if info, err := os.Stat(activePath); err == nil {
		if info.Size() > 0 {
			crashName := fmt.Sprintf("crash-%s.log", time.Now().Format("20060102-150405"))
			crashPath := uniqueLogPath(logDir, crashName)
			if err := os.Rename(activePath, crashPath); err == nil {
				recoveredCrash = filepath.Base(crashPath)
				pruneRotatedLogs(logDir, "crash-", maxRetainedLogFile)
			}
		} else {
			_ = os.Remove(activePath)
		}
	}

	f, err := os.OpenFile(activePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}

	m.mu.Lock()
	if m.activeFile != nil {
		_ = m.activeFile.Close()
	}
	m.logDir = logDir
	m.activeFile = f
	m.activeBytes = 0
	m.hasError = false
	m.sessionActive = true
	header := fmt.Sprintf("=== CHZZK OBS Dock Session Start (%s, %s) ===\n", time.Now().Format("2006-01-02 15:04:05"), currentAppVersion)
	if n, err := f.WriteString(header); err == nil {
		m.activeBytes += int64(n)
	}
	m.mu.Unlock()

	if recoveredCrash != "" {
		m.Log(LevelWarn, "[Logger] 직전 세션 비정상 종료 감지 -> 크래시 로그 보존: %s", recoveredCrash)
	}
	return nil
}

// FinalizeSessionLog: 정상 종료 시 호출되며, ERROR가 있던 세션만 error-*.log로 로테이션 저장하고 캐시를 정리합니다.
func (m *MemoryLogger) FinalizeSessionLog() {
	m.mu.Lock()
	logDir := m.logDir
	hasErr := m.hasError
	var entries []LogEntry
	if hasErr && logDir != "" {
		entries = append([]LogEntry(nil), m.entries...)
	}
	m.hasError = false
	m.logDir = ""
	m.sessionActive = false
	if m.activeFile != nil {
		_ = m.activeFile.Close()
		m.activeFile = nil
	}
	m.mu.Unlock()

	if logDir == "" {
		return
	}
	activePath := filepath.Join(logDir, activeSessionFile)

	if hasErr {
		saveErrorReport(logDir, entries)
	}
	_ = os.Remove(activePath)
}

func saveErrorReport(logDir string, entries []LogEntry) string {
	if logDir == "" || len(entries) == 0 {
		return ""
	}
	errName := fmt.Sprintf("error-%s.log", time.Now().Format("20060102-150405"))
	errPath := uniqueLogPath(logDir, errName)
	report := formatLogsReport(entries)
	if err := os.WriteFile(errPath, []byte(report), 0600); err != nil {
		return ""
	}
	pruneRotatedLogs(logDir, "error-", maxRetainedLogFile)
	return filepath.Base(errPath)
}

func uniqueLogPath(dir, filename string) string {
	candidate := filepath.Join(dir, filename)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate
	}
	ext := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	for i := 1; i < 100; i++ {
		alt := filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, i, ext))
		if _, err := os.Stat(alt); os.IsNotExist(err) {
			return alt
		}
	}
	return candidate
}

func pruneRotatedLogs(dir, prefix string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".log") {
			names = append(names, name)
		}
	}
	if len(names) <= keep {
		return
	}
	sort.Strings(names)
	for _, oldName := range names[:len(names)-keep] {
		_ = os.Remove(filepath.Join(dir, oldName))
	}
}

var (
	currentAppVersion = "unknown"
)

// SetAppVersion: 진단 리포트용 앱 버전 설정
func SetAppVersion(ver string) {
	if ver != "" {
		currentAppVersion = ver
	}
}

func formatLogsReport(entries []LogEntry) string {
	// 락 경합을 줄이기 위해 OS/하드웨어 사양은 락 밖에서 수집합니다.
	specLines := GetSystemSpecLines(currentAppVersion)

	var sb strings.Builder
	sb.Grow(len(entries)*96 + 1024)
	sb.WriteString("==============================================================================\n")
	sb.WriteString(fmt.Sprintf("  CHZZK OBS Dock - 시스템 진단 리포트 (%s)\n", time.Now().Format("2006-01-02 15:04:05")))
	sb.WriteString("==============================================================================\n")

	for _, line := range specLines {
		sb.WriteString(line)
		sb.WriteByte('\n')
	}

	sb.WriteString("------------------------------------------------------------------------------\n")
	sb.WriteString("  [최근 실행 및 오류 로그]\n")
	sb.WriteString("------------------------------------------------------------------------------\n")

	for _, e := range entries {
		sb.WriteString(fmt.Sprintf("[%s] [%-5s] %s\n",
			e.Timestamp.Format("2006-01-02 15:04:05"),
			e.Level.String(),
			e.Message,
		))
	}

	if len(entries) == 0 {
		sb.WriteString("(기록된 로그가 없습니다.)\n")
	}

	sb.WriteString("==============================================================================\n")
	return sb.String()
}

func LogInfo(format string, args ...interface{}) {
	appLogger.Log(LevelInfo, format, args...)
}

func LogWarn(format string, args ...interface{}) {
	appLogger.Log(LevelWarn, format, args...)
}

func LogError(format string, args ...interface{}) {
	appLogger.Log(LevelError, format, args...)
}

func InitSessionLog() error {
	return appLogger.InitSessionLog("")
}

func FinalizeSessionLog() {
	appLogger.FinalizeSessionLog()
}

// OpenLogDir: 영속 오류·크래시 로그 폴더를 탐색기에서 열람
func OpenLogDir() error {
	return openLogFolder(GetLogDir())
}

func openLogFolder(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	cmd := exec.Command("explorer.exe", dir)
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// diagnosticSnapshot은 열람용 사본만 가린다. 세션 기록과 기존 진단 리포트는 그대로 둔다.
func (m *MemoryLogger) diagnosticSnapshot() string {
	_, text, _ := m.diagnosticSnapshotSince(0, false)
	return text
}

// Only copy and redact entries after the logger changes. The first read of a
// document needs a snapshot even when no entries have been logged.
func (m *MemoryLogger) diagnosticSnapshotSince(previous uint64, known bool) (uint64, string, bool) {
	m.mu.RLock()
	revision := m.logRevision
	if known && previous == revision {
		m.mu.RUnlock()
		return revision, "", false
	}
	entries := append([]LogEntry(nil), m.entries[max(0, len(m.entries)-diagnosticLogLimit):]...)
	m.mu.RUnlock()

	var text strings.Builder
	var pendingOmitPrefix string
	var pendingOmitTime string
	var pendingOmitLevel LogLevel
	pendingOmitCount := 0
	flushOmit := func() {
		if pendingOmitCount == 0 {
			return
		}
		if pendingOmitCount == 1 {
			fmt.Fprintf(&text, "[%s] [%-5s] %s\n", pendingOmitTime, pendingOmitLevel, pendingOmitPrefix)
		} else {
			fmt.Fprintf(&text, "[%s] [%-5s] %s (x%d)\n", pendingOmitTime, pendingOmitLevel, pendingOmitPrefix, pendingOmitCount)
		}
		pendingOmitCount = 0
	}

	for _, entry := range entries {
		redacted := redactDiagnosticMessage(entry)
		if strings.HasSuffix(redacted, " [외부 출력 생략]") {
			if pendingOmitCount > 0 && pendingOmitPrefix == redacted && pendingOmitLevel == entry.Level {
				pendingOmitCount++
				continue
			}
			flushOmit()
			pendingOmitPrefix = redacted
			pendingOmitTime = entry.Timestamp.Format("2006-01-02 15:04:05")
			pendingOmitLevel = entry.Level
			pendingOmitCount = 1
			continue
		}
		flushOmit()
		fmt.Fprintf(&text, "[%s] [%-5s] %s\n", entry.Timestamp.Format("2006-01-02 15:04:05"), entry.Level, redacted)
	}
	flushOmit()
	return revision, text.String(), true
}

// 허용된 내부 자식 프로세스 태그만 부분 가림을 거쳐 표시한다.
var allowedSubprocessTags = []string{
	"[Webview Login]",
	"[Webview Error]",
	"[Webview]",
	"[Login Webview]",
	"[Chat Webview]",
	"[Remote Webview]",
	"[Custom Remote Webview]",
	"[Credentials]",
	"[WebView2]",
}

var (
	reLineBreaks     = regexp.MustCompile(`[\r\n]+`)
	reAuthScheme     = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[^\s,;)}\]]+`)
	reSecretJSON     = regexp.MustCompile(`(?i)("(?:stream[-_]?key|api[-_]?key|client[-_]?secret|secret|password|signature|authorization|cookie|nid_aut|nid_ses|nid_jst|access[-_]?token|refresh[-_]?token|token[-_]?id|invite[-_]?(?:code|link|url)|overlay[-_]?url|session[-_]?id|request[-_]?id)"\s*:\s*)"[^"]*"`)
	reSecretKV       = regexp.MustCompile(`(?i)\b(NID_AUT|NID_SES|NID_JST|(?:proxy-)?authorization|set-cookie|cookie|password|signature|(?:client[-_ ]?)?secret|(?:stream|api)[-_ ]?key|(?:access|refresh)[-_ ]?token|token[-_ ]?id|token|invite[-_ ]?(?:code|link|url)|overlay[-_ ]?url|(?:session|request)[-_ ]?id|x-(?:auth-token|api-key|chzzkdock-request-id))\s*([:=])\s*(?:'[^']*'|"[^"]*"|[^\s,;)}\]]+)`)
	reSecretLabelKR  = regexp.MustCompile(`(스트림\s*키|초대\s*링크)\s*([:=])\s*[^\s,;)}\]]+`)
	reEmail          = regexp.MustCompile(`[\w.%+\-]+@[\w.\-]+`)
	reWinUserPath    = regexp.MustCompile(`(?i)([a-z]:[\\/]+Users[\\/]+)[^\\/\s"']+`)
	reSensitiveURL   = regexp.MustCompile(`(?i)\b((?:wss?|rtmps?)://[^/\s"']+|https?://[^/\s"']+/overlay)/[^\s"']*`)
	reURLQuerySecret = regexp.MustCompile(`(?i)([?&](?:access_token|refresh_token|token|key|code|invite|sig|signature|secret)=)[^&#\s"']+`)
)

func hasAllowedSubprocessTag(rest string) bool {
	for _, tag := range allowedSubprocessTags {
		if strings.HasPrefix(rest, tag) {
			return true
		}
	}
	return false
}

func redactDiagnosticMessage(entry LogEntry) string {
	message := entry.Message
	// 알 수 없는 외부 프로세스 출력·패닉 원문만 생략하고, 내부 태그 로그는 부분 가림 후 표시한다.
	if strings.HasPrefix(message, "[Subprocess] ") {
		rest := strings.TrimPrefix(message, "[Subprocess] ")
		if !hasAllowedSubprocessTag(rest) {
			return "[Subprocess] [외부 출력 생략]"
		}
	} else if entry.Level == LevelWarn && strings.HasPrefix(message, "[Watchdog] ") {
		return "[Watchdog] [외부 출력 생략]"
	}
	if len(message) > 1024 {
		message = message[:1024] + "... [긴 메시지 생략]"
	}
	message = reLineBreaks.ReplaceAllString(message, " | ")
	message = reSecretJSON.ReplaceAllString(message, `${1}"[가림]"`)
	message = reAuthScheme.ReplaceAllString(message, `${1} [가림]`)
	message = reSecretKV.ReplaceAllString(message, `${1}${2}[가림]`)
	message = reSecretLabelKR.ReplaceAllString(message, `${1}${2} [가림]`)
	message = reSensitiveURL.ReplaceAllString(message, `${1}/[가림]`)
	message = reURLQuerySecret.ReplaceAllString(message, `${1}[가림]`)
	message = reEmail.ReplaceAllString(message, "[가림]")
	message = reWinUserPath.ReplaceAllString(message, `${1}[가림]`)
	return message
}
