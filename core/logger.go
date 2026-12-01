package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ==============================================================================
//  In-Memory Logger
//  - 디버깅을 위해 메모리 링 버퍼(최대 10,000줄)에 로그를 보관
//  - 프로그램 종료 시 자동 소멸 (비저장 시 휘발)
//  - 트레이 메뉴에서 [로그 확인하기] (메모장 실행) / [진단 리포트 클립보드 복사]
//  - ERROR 레벨 발생 시 윈도우 알림(Alert) 자동 트리거
// ==============================================================================

const (
	MaxLogEntries = 10000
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
	mu      sync.RWMutex
	entries []LogEntry
}

var (
	appLogger = &MemoryLogger{
		entries: make([]LogEntry, 0, 500),
	}
)

// Log: 메모리 버퍼에 로그 기록 및 표준 출력 전달
func (m *MemoryLogger) Log(level LogLevel, format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	entry := LogEntry{
		Timestamp: time.Now(),
		Level:     level,
		Message:   msg,
	}

	m.mu.Lock()
	if len(m.entries) >= MaxLogEntries {
		// 원형 FIFO 유지: 앞쪽 500개 제거 및 백킹 배열 참조 해제(GC 허용)
		copy(m.entries, m.entries[500:])
		clear(m.entries[len(m.entries)-500:])
		m.entries = m.entries[:len(m.entries)-500]
	}
	m.entries = append(m.entries, entry)
	m.mu.Unlock()

	// 터미널 및 디버그 출력
	timeStr := entry.Timestamp.Format("2006-01-02 15:04:05")
	fmt.Printf("[%s] [%s] %s\n", timeStr, level.String(), msg)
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
	m.mu.RLock()
	defer m.mu.RUnlock()

	var sb strings.Builder
	sb.WriteString("==============================================================================\n")
	sb.WriteString(fmt.Sprintf("  CHZZK OBS Dock - 시스템 진단 리포트 (%s)\n", time.Now().Format("2006-01-02 15:04:05")))
	sb.WriteString("==============================================================================\n")

	// 하드웨어 및 OS 시스템 사양 출력
	specLines := GetSystemSpecLines(currentAppVersion)
	for _, line := range specLines {
		sb.WriteString(line + "\n")
	}

	sb.WriteString("------------------------------------------------------------------------------\n")
	sb.WriteString("  [최근 실행 및 오류 로그]\n")
	sb.WriteString("------------------------------------------------------------------------------\n")

	for _, e := range m.entries {
		sb.WriteString(fmt.Sprintf("[%s] [%-5s] %s\n",
			e.Timestamp.Format("2006-01-02 15:04:05"),
			e.Level.String(),
			e.Message,
		))
	}

	if len(m.entries) == 0 {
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
