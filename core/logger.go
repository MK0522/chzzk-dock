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
	MaxLogEntries      = 10000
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
	mu          sync.RWMutex
	entries     []LogEntry
	logRevision uint64
	hasError    bool
	logDir      string
	activeFile  *os.File
	activeBytes int64
}

var (
	appLogger = &MemoryLogger{
		entries: make([]LogEntry, 0, 500),
	}
)

// GetLogDir: 영속 오류·크래시 로그가 저장되는 %LOCALAPPDATA%\ChzzkObsDock\logs 경로 반환
func GetLogDir() string {
	return filepath.Join(appDataDir(), "logs")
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

	m.mu.Lock()
	if len(m.entries) >= MaxLogEntries {
		// 원형 FIFO 유지: 앞쪽 500개 제거 및 백킹 배열 참조 해제(GC 허용)
		copy(m.entries, m.entries[500:])
		clear(m.entries[len(m.entries)-500:])
		m.entries = m.entries[:len(m.entries)-500]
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

	_, _ = os.Stdout.WriteString(line)
}

// InitSessionLog: 직전 비정상 종료 캐시(session-active.log)를 감지·보존하고 새 세션 캐시를 엽니다.
func (m *MemoryLogger) InitSessionLog(logDir string) error {
	if logDir == "" {
		logDir = GetLogDir()
	}
	if err := os.MkdirAll(logDir, 0755); err != nil {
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

	f, err := os.OpenFile(activePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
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
		errName := fmt.Sprintf("error-%s.log", time.Now().Format("20060102-150405"))
		errPath := uniqueLogPath(logDir, errName)
		report := m.GetLogsText()
		if err := os.WriteFile(errPath, []byte(report), 0644); err == nil {
			pruneRotatedLogs(logDir, "error-", maxRetainedLogFile)
		}
	}
	_ = os.Remove(activePath)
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

// GetLogsText: 하드웨어/OS 사양과 수집된 메모리 로그 전체를 텍스트로 반환
func (m *MemoryLogger) GetLogsText() string {
	// 락 경합을 줄이기 위해 OS/하드웨어 사양은 락 밖에서 수집합니다.
	specLines := GetSystemSpecLines(currentAppVersion)

	m.mu.RLock()
	entries := append([]LogEntry(nil), m.entries...)
	m.mu.RUnlock()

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

func GetLogsText() string {
	return appLogger.GetLogsText()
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
	if err := os.MkdirAll(dir, 0755); err != nil {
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
	const limit = 500
	m.mu.RLock()
	revision := m.logRevision
	if known && previous == revision {
		m.mu.RUnlock()
		return revision, "", false
	}
	entries := append([]LogEntry(nil), m.entries[max(0, len(m.entries)-limit):]...)
	m.mu.RUnlock()

	var text strings.Builder
	for _, entry := range entries {
		fmt.Fprintf(&text, "[%s] [%-5s] %s\n", entry.Timestamp.Format("2006-01-02 15:04:05"), entry.Level, redactDiagnosticMessage(entry))
	}
	return revision, text.String(), true
}

// 일부 응답은 문자열 중간에서 잘리므로 필드 단위 파싱 대신 해당 지점부터 숨긴다.
var diagnosticPrivateTail = regexp.MustCompile(
	`(?i)[\r\n{]|(?:https?|wss?|rtmps?)://|[a-z]:[\\/]|\\\\|[?&][\w.-]+=|스트리머\s*['"]|스트림\s*키|채널\s*ID|초대\s*링크` +
		`|\b(?:body|raw|msg|headers?|authorization|cookie|nid_aut|nid_ses|bearer|password|signature|(?:client[-_ ]?)?secret)\b` +
		`|\b(?:[\w-]*token(?:id)?|(?:user|session|request)[-_ ]?id|channel[-_ ]?name|(?:api|stream)[-_ ]?key|invite(?:code|link|url)?|overlay[-_ ]?url)\b` +
		`|(?:Broadcast PUT failed \(status \d+\)|단축키 ad-timeline 조회 실패|\[AdHUD\] 폴링 실패)[: (]`)

var diagnosticIdentifier = regexp.MustCompile(
	`(?i)\b(?:channel(?:[ _-]?id)?|cid|(?:party|member|setting)no)\s*[:=]\s*[^, )]+|[\w.%+\-]+@[\w.\-]+|\b[a-f0-9]{24,}\b`)

func redactDiagnosticMessage(entry LogEntry) string {
	message := entry.Message
	// 로그인·웹뷰 하위 프로세스의 원문은 형식을 보장할 수 없다.
	if strings.HasPrefix(message, "[Subprocess] ") || (entry.Level == LevelWarn && strings.HasPrefix(message, "[Watchdog] ")) {
		category, _, _ := strings.Cut(message, " ")
		return category + " [외부 출력 생략]"
	}
	if len(message) > 1024 {
		return "[긴 메시지 생략]"
	}
	if at := diagnosticPrivateTail.FindStringIndex(message); at != nil {
		message = message[:at[0]] + "[가림]"
	}
	return diagnosticIdentifier.ReplaceAllString(message, "[가림]")
}
