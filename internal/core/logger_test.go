package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func countPrefixedLogs(t *testing.T, dir, prefix string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".log") {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestSessionLog_CleanAndWarnOnlyRemovesCache(t *testing.T) {
	dir := t.TempDir()
	logger := &MemoryLogger{entries: make([]LogEntry, 0, 16)}

	if err := logger.InitSessionLog(dir); err != nil {
		t.Fatalf("InitSessionLog failed: %v", err)
	}
	logger.Log(LevelInfo, "startup ok")
	logger.Log(LevelWarn, "minor warning should not persist")
	logger.FinalizeSessionLog()

	if _, err := os.Stat(filepath.Join(dir, activeSessionFile)); !os.IsNotExist(err) {
		t.Fatalf("expected active session cache to be removed on clean shutdown")
	}
	if errs := countPrefixedLogs(t, dir, "error-"); len(errs) != 0 {
		t.Fatalf("expected no error logs for warn-only session, got %v", errs)
	}
}

func TestSessionLog_ErrorPersistsAndRotates(t *testing.T) {
	dir := t.TempDir()

	for i := 0; i < 5; i++ {
		logger := &MemoryLogger{entries: make([]LogEntry, 0, 16)}
		if err := logger.InitSessionLog(dir); err != nil {
			t.Fatalf("InitSessionLog(%d) failed: %v", i, err)
		}
		logger.Log(LevelError, "fatal error #%d", i)
		logger.FinalizeSessionLog()
	}

	errs := countPrefixedLogs(t, dir, "error-")
	if len(errs) != maxRetainedLogFile {
		t.Fatalf("expected %d rotated error logs, got %d (%v)", maxRetainedLogFile, len(errs), errs)
	}
}

func TestSessionLog_CrashRecoveryAndRotation(t *testing.T) {
	dir := t.TempDir()

	for i := 0; i < 4; i++ {
		activePath := filepath.Join(dir, activeSessionFile)
		if err := os.WriteFile(activePath, []byte(fmt.Sprintf("crashed line %d\n", i)), 0644); err != nil {
			t.Fatalf("seed crash cache failed: %v", err)
		}
		logger := &MemoryLogger{entries: make([]LogEntry, 0, 16)}
		if err := logger.InitSessionLog(dir); err != nil {
			t.Fatalf("InitSessionLog(%d) failed: %v", i, err)
		}
		logger.FinalizeSessionLog()
	}

	crashes := countPrefixedLogs(t, dir, "crash-")
	if len(crashes) != maxRetainedLogFile {
		t.Fatalf("expected %d rotated crash logs, got %d (%v)", maxRetainedLogFile, len(crashes), crashes)
	}
}

func TestDiagnosticLogSnapshot(t *testing.T) {
	var logger MemoryLogger
	if got := logger.diagnosticSnapshot(); got != "" {
		t.Fatal("empty viewer should have no entries")
	}
	logger.entries = append(logger.entries, LogEntry{Message: "oldest"})
	for i := 0; i < 499; i++ {
		logger.entries = append(logger.entries, LogEntry{Message: fmt.Sprintf("test-%d", i)})
	}
	logger.entries = append(logger.entries, LogEntry{Message: strings.Repeat("large", 300)})
	got := logger.diagnosticSnapshot()
	if strings.Count(got, "\n") != 500 || strings.Contains(got, "oldest") || strings.Contains(got, "large") || !strings.Contains(got, "test-0\n") || !strings.Contains(got, "test-498\n") {
		t.Fatal("expected a bounded tail of 500 lines")
	}
}

func TestDiagnosticLogRedaction(t *testing.T) {
	const secret = "PrivateMock"
	for _, input := range []string{
		"NID_AUT=PrivateMock", "NID_SES=PrivateMock", "Proxy-Authorization: Basic PrivateMock", "Bearer PrivateMock",
		"Set-Cookie: stuff=PrivateMock", "X-Api-Key: PrivateMock", "channelId=PrivateMock", "channel=PrivateMock",
		"{\"streamKey\":\"PrivateMock\"}", "스트림 키: PrivateMock", "inviteCode=PrivateMock",
		"https://host/PrivateMock?next=PrivateMock", "wss://host/overlay/PrivateMock", "/route?access_token=PrivateMock",
		"C:\\Users\\PrivateMock\\AppData\\stuff", "스트리머 'PrivateMock' (채널 ID: PrivateMock)",
		"body={\"test\":\"PrivateMock", "raw=PrivateMock", "msg=PrivateMock", "settingNo=PrivateMock",
		"[AdHUD] 폴링 실패 (cid=123): 에러 PrivateMock", "[AdHUD] 단축키 ad-timeline 조회 실패: 에러 PrivateMock",
		"[BFF] Broadcast PUT failed (status 400): PrivateMock", "token: 'PrivateMock item'", "Header: PrivateMock",
		"partyNo=PrivateMock", "memberNo=PrivateMock", "이름 PrivateMock@example.invalid",
		"sessionId=PrivateMock", "clientSecret=PrivateMock", "X-Auth-Token: PrivateMock", "stream_key=PrivateMock",
		"overlayUrl: /overlay/PrivateMock", "inviteURL=PrivateMock", "초대 링크: PrivateMock", "tokenId=PrivateMock",
		"X-ChzzkDock-Request-ID: PrivateMock", "userId=PrivateMock", "channel_name=PrivateMock",
		"signature=PrivateMock", "authorization=Bearer PrivateMock", "NID_AUT=PrivateMock; NID_SES=PrivateMock",
	} {
		logger := MemoryLogger{entries: []LogEntry{{Level: LevelError, Message: "[SYS-405] " + input}}}
		got := logger.diagnosticSnapshot()
		if strings.Contains(got, secret) || !strings.Contains(got, "[ERROR] [SYS-405]") || !strings.Contains(logger.entries[0].Message, secret) {
			t.Errorf("incorrect diagnostic redaction for %q: %s", input, got)
		}
	}
	normal := "[Party] 파티 후원 시작 실패 (status=403)"
	if got := redactDiagnosticMessage(LogEntry{Message: normal}); got != normal {
		t.Errorf("missing diagnostic context: %s", got)
	}
}

func BenchmarkDiagnosticSnapshot(b *testing.B) {
	var logger MemoryLogger
	for range 500 {
		logger.entries = append(logger.entries, LogEntry{Message: "[Party] 파티 후원 시작 실패 (channel=example, partyNo=123, settingNo=123, status=403)"})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		logger.diagnosticSnapshot()
	}
}

func TestDiagnosticLogChildOutput(t *testing.T) {
	for _, entry := range []LogEntry{
		{Level: LevelWarn, Message: "[Watchdog] PrivateMock"},
		{Level: LevelError, Message: "[Subprocess] panic: PrivateMock"},
		{Level: LevelInfo, Message: "[Subprocess] [Webview] PrivateMock"},
	} {
		logger := MemoryLogger{entries: []LogEntry{entry}}
		category, _, _ := strings.Cut(entry.Message, " ")
		got := logger.diagnosticSnapshot()
		if strings.Contains(got, "PrivateMock") || !strings.Contains(got, category) || logger.entries[0].Message != entry.Message {
			t.Fatalf("unexpected child output: %s", got)
		}
	}
	logger := MemoryLogger{entries: []LogEntry{{Level: LevelInfo, Message: "[Watchdog] OBS Studio 종료"}}}
	if !strings.Contains(logger.diagnosticSnapshot(), "OBS Studio 종료") {
		t.Fatal("internal event lost")
	}
}

func TestDiagnosticLogAfterViewerClose(t *testing.T) {
	dir := t.TempDir()
	var logger MemoryLogger
	if err := logger.InitSessionLog(dir); err != nil {
		t.Fatal(err)
	}
	logger.Log(LevelInfo, "before")
	if got := logger.diagnosticSnapshot(); !strings.Contains(got, "before") {
		t.Error("missing first entry")
	}
	// Closing the viewer stops snapshot reads, not session recording.
	logger.Log(LevelError, "after viewer closed")
	active, err := os.ReadFile(filepath.Join(dir, activeSessionFile))
	if err != nil || !strings.Contains(string(active), "after viewer closed") {
		t.Error("error not written to session cache")
	}
	logger.FinalizeSessionLog()
	files := countPrefixedLogs(t, dir, "error-")
	if len(files) != 1 {
		t.Fatalf("expected one error file, got %d", len(files))
	}
	body, err := os.ReadFile(filepath.Join(dir, files[0]))
	if err != nil || !strings.Contains(string(body), "after viewer closed") {
		t.Error("missing persisted error")
	}
}

func TestDiagnosticLogSource(t *testing.T) {
	const origin = "http://127.0.0.1:9988"
	const target = origin + "/ui/diagnostic-log/index.html"
	if !isDiagnosticLogSource(target, target, target) {
		t.Fatal("blocked dedicated diagnostic page")
	}
	for _, invalid := range []string{"", "http://localhost:9988" + diagnosticLogPath, "http://127.0.0.1:9989" + diagnosticLogPath, target + "?view=remote", target + "#fragment", origin + "/", origin + "/ui/main-dock/index.html", "https://chzzk.naver.com/"} {
		if isDiagnosticLogSource(invalid, target, target) || isDiagnosticLogSource(target, invalid, target) {
			t.Errorf("accepted non-diagnostic source %q", invalid)
		}
	}
}

func TestDiagnosticLogShownSnapshot(t *testing.T) {
	var s diagnosticLogSnapshots
	a := s.offer("first sanitized")
	if s.visible(a.revision) != "" {
		t.Fatal("undisplayed offer was allowed for export")
	}
	s.acknowledge(a.revision)
	b := s.offer("second sanitized")
	c := s.offer("third sanitized")
	s.acknowledge(b.revision) // a rotated-away offer cannot replace the displayed snapshot
	if s.offer(c.text) != c || s.visible(a.revision) != a.text || s.visible(b.revision) != "" || s.visible(c.revision) != "" {
		t.Fatal("the export did not keep the displayed revision")
	}
	s.acknowledge(c.revision)
	if s.visible(c.revision) != c.text || s.visible(a.revision) != "" {
		t.Fatal("display acknowledgement did not rotate the export snapshot")
	}
}

func TestDiagnosticSaveProtectsAutomaticLogs(t *testing.T) {
	root := filepath.Join(t.TempDir(), "logs")
	cases := []struct {
		path string
		want bool
	}{
		{activeSessionFile, true},
		{"ERROR-20261215-060000.LOG", true},
		{"crash-20261215-060000.log", true},
		{filepath.Join("remote", "remote.log"), true},
		{filepath.Join("remote", "REMOTE-PREVIOUS.LOG"), true},
		{"chzzk-dock-20261215-060000.log", false},
		{"error-notes.txt", false},
		{filepath.Join("exports", "error-note.log"), false},
		{filepath.Join("..", "other", "session-active.log"), false},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			if got := isManagedDiagnosticLog(root, filepath.Join(root, c.path)); got != c.want {
				t.Fatalf("isManagedDiagnosticLog(%q) = %t, want %t", c.path, got, c.want)
			}
		})
	}
}

func TestDiagnosticSaveNewFileKeepsExistingBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostic.log")
	want := "가린 로그\n두 번째 줄\n"
	if err := writeNewDiagnosticLog(path, want); err != nil {
		t.Fatal(err)
	}
	if err := writeNewDiagnosticLog(path, "existing content must not change"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second save = %v, want ErrExist", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("saved file = %q, %v", got, err)
	}
}
