package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ==============================================================================
//  In-Memory Logger + Session Crash Cache & Error Log Rotation
//  - 디버깅을 위해 메모리 링 버퍼(최대 10,000줄)에 로그를 보관
//  - 실행 중 session-active.log에 캐시하고, 다음 시작 시 남아 있으면 crash-*.log로 보존
//  - 정상 종료 시 ERROR 로그가 1건 이상 있으면 error-*.log로 저장 (최근 3개 로테이션)
//  - 트레이 메뉴에서 [로그 확인하기] / [진단 리포트 클립보드 복사] / [저장된 로그 폴더]
// ==============================================================================

const (
	MaxLogEntries      = 10000
	activeSessionFile  = "session-active.log"
	maxRetainedLogFile = 3
	maxActiveLogBytes  = 5 * 1024 * 1024
)

type LogLevel int

const (
	LevelDebug LogLevel = iota
	LevelInfo
	LevelWarn
	LevelError
)

func (l LogLevel) String() string {
	switch l {
	case LevelDebug:
		return "DEBUG"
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

// Global Logging Functions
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

// InitSessionLog: 전역 로거 세션 캐시 초기화 및 비정상 종료 복구
func InitSessionLog() error {
	return appLogger.InitSessionLog("")
}

// FinalizeSessionLog: 전역 로거 정상 종료 처리
func FinalizeSessionLog() {
	appLogger.FinalizeSessionLog()
}

// OpenLogDir: 영속 오류·크래시 로그 폴더를 탐색기에서 열람
func OpenLogDir() error {
	dir := GetLogDir()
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

// ViewLogsInNotepad: 메모리에 저장된 로그를 임시 파일로 작성 후 메모장(notepad.exe)으로 열람
func ViewLogsInNotepad() error {
	logText := appLogger.GetLogsText()
	tempDir := os.TempDir()
	logPath := filepath.Join(tempDir, "chzzk_dock_current_logs.txt")

	if err := os.WriteFile(logPath, []byte(logText), 0644); err != nil {
		LogError("임시 로그 파일 생성 실패: %v", err)
		return err
	}

	cmd := exec.Command("notepad.exe", logPath)
	if err := cmd.Start(); err != nil {
		LogError("메모장 실행 실패: %v", err)
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

// CopyLogsToClipboard: 진단 리포트 전체를 클립보드에 복사
func CopyLogsToClipboard() error {
	logText := appLogger.GetLogsText()
	if err := SetClipboardText(logText); err != nil {
		LogError("클립보드 복사 실패: %v", err)
		return err
	}
	LogInfo("진단 리포트 클립보드 복사 완료 (%d bytes)", len(logText))
	if GlobalTray != nil {
		GlobalTray.ShowNotification("CHZZK OBS Dock", "시스템 진단 리포트가 클립보드에 복사되었습니다.\n(개발자에게 그대로 붙여넣기 하시면 됩니다.)")
	}
	return nil
}
