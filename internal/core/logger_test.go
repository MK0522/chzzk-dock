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
		if err := os.WriteFile(activePath, []byte(fmt.Sprintf("crashed line %d\n", i)), 0600); err != nil {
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
	for i := 0; i < 999; i++ {
		logger.entries = append(logger.entries, LogEntry{Message: fmt.Sprintf("test-%d", i)})
	}
	logger.entries = append(logger.entries, LogEntry{Message: strings.Repeat("large", 300)})
	got := logger.diagnosticSnapshot()
	if strings.Count(got, "\n") != 1000 || strings.Contains(got, "oldest") || strings.Contains(got, strings.Repeat("large", 300)) || !strings.Contains(got, "[긴 메시지 생략]") || !strings.Contains(got, "test-0\n") || !strings.Contains(got, "test-998\n") {
		t.Fatal("expected a bounded tail of 1000 lines")
	}
}

func TestSessionLog_RolloverSavesErrorAndRestarts(t *testing.T) {
	dir := t.TempDir()
	logger := &MemoryLogger{entries: make([]LogEntry, 0, MaxLogEntries)}
	if err := logger.InitSessionLog(dir); err != nil {
		t.Fatalf("InitSessionLog failed: %v", err)
	}
	logger.Log(LevelError, "boom before rollover")
	for i := 1; i < MaxLogEntries; i++ {
		logger.Log(LevelInfo, "line-%d", i)
	}
	if errs := countPrefixedLogs(t, dir, "error-"); len(errs) != 0 {
		t.Fatalf("expected no error log before rollover, got %v", errs)
	}

	// 1001번째 로그 진입 시 직전 오류 구간을 error-*.log로 저장하고 버퍼·활성 파일을 새로 시작한다.
	logger.Log(LevelInfo, "after-rollover")
	errs := countPrefixedLogs(t, dir, "error-")
	if len(errs) != 1 {
		t.Fatalf("expected 1 persisted error log after rollover, got %d (%v)", len(errs), errs)
	}
	body, err := os.ReadFile(filepath.Join(dir, errs[0]))
	if err != nil || !strings.Contains(string(body), "boom before rollover") {
		t.Fatalf("expected rolled error log to contain prior error")
	}
	if len(logger.entries) != 2 || logger.hasError {
		t.Fatalf("expected logger reset to notice + 1 clean entry, got len=%d hasError=%v", len(logger.entries), logger.hasError)
	}
	if !strings.Contains(logger.entries[0].Message, errs[0]) {
		t.Fatalf("expected rollover notice to reference saved file %q, got %q", errs[0], logger.entries[0].Message)
	}
	active, err := os.ReadFile(filepath.Join(dir, activeSessionFile))
	if err != nil || !strings.Contains(string(active), "after-rollover") || !strings.Contains(string(active), errs[0]) || strings.Contains(string(active), "boom before rollover") {
		t.Fatalf("expected active session log to restart cleanly with saved file notice")
	}
	// 오류 없이 종료 시 추가 error-*.log는 생성되지 않아야 한다.
	logger.FinalizeSessionLog()
	if errs := countPrefixedLogs(t, dir, "error-"); len(errs) != 1 {
		t.Fatalf("expected no extra error log on clean finalize, got %v", errs)
	}
}

func TestSessionLog_RolloverWithoutErrorDoesNotPersist(t *testing.T) {
	dir := t.TempDir()
	logger := &MemoryLogger{entries: make([]LogEntry, 0, MaxLogEntries)}
	if err := logger.InitSessionLog(dir); err != nil {
		t.Fatalf("InitSessionLog failed: %v", err)
	}
	for i := 0; i < MaxLogEntries; i++ {
		logger.Log(LevelInfo, "info-%d", i)
	}
	logger.Log(LevelInfo, "fresh-start")
	if errs := countPrefixedLogs(t, dir, "error-"); len(errs) != 0 {
		t.Fatalf("expected no error log for info-only rollover, got %v", errs)
	}
	if len(logger.entries) != 2 || !strings.Contains(logger.entries[0].Message, "새 로그 작성") {
		t.Fatalf("expected restarted buffer len=2 with notice, got len=%d (%q)", len(logger.entries), logger.entries[0].Message)
	}
	logger.FinalizeSessionLog()
}

func TestSessionLog_FinalizeIdempotent(t *testing.T) {
	dir := t.TempDir()
	logger := &MemoryLogger{entries: make([]LogEntry, 0, MaxLogEntries)}
	if err := logger.InitSessionLog(dir); err != nil {
		t.Fatalf("InitSessionLog failed: %v", err)
	}
	logger.Log(LevelError, "single error")
	logger.FinalizeSessionLog()
	logger.FinalizeSessionLog()
	if errs := countPrefixedLogs(t, dir, "error-"); len(errs) != 1 {
		t.Fatalf("expected exactly 1 error log from repeated finalize, got %v", errs)
	}
}

func TestDiagnosticLogRedaction(t *testing.T) {
	const secret = "PrivateMock"
	// Secrets must be masked in place without hiding unrelated context on the same line.
	for _, input := range []string{
		"NID_AUT=PrivateMock", "NID_SES=PrivateMock", "NID_JST=PrivateMock",
		"Proxy-Authorization: Basic PrivateMock", "Bearer PrivateMock",
		"Set-Cookie: stuff=PrivateMock", "X-Api-Key: PrivateMock",
		`{"streamKey":"PrivateMock"}`, "스트림 키: PrivateMock", "inviteCode=PrivateMock",
		"wss://host/overlay/PrivateMock", "/route?access_token=PrivateMock",
		`C:\Users\PrivateMock\AppData\stuff`,
		"token: 'PrivateMock item'", "sessionId=PrivateMock", "clientSecret=PrivateMock",
		"X-Auth-Token: PrivateMock", "stream_key=PrivateMock",
		"overlayUrl: /overlay/PrivateMock", "inviteURL=PrivateMock", "초대 링크: PrivateMock", "tokenId=PrivateMock",
		"X-ChzzkDock-Request-ID: PrivateMock",
		"signature=PrivateMock", "authorization=Bearer PrivateMock", "NID_AUT=PrivateMock; NID_SES=PrivateMock",
		"이름 PrivateMock@example.invalid",
	} {
		logger := MemoryLogger{entries: []LogEntry{{Level: LevelError, Message: "[SYS-405] " + input + " tail=ok"}}}
		got := logger.diagnosticSnapshot()
		if strings.Contains(got, secret) || !strings.Contains(got, "[ERROR] [SYS-405]") || !strings.Contains(got, "tail=ok") || !strings.Contains(logger.entries[0].Message, secret) {
			t.Errorf("incorrect diagnostic redaction for %q: %s", input, got)
		}
	}

	// Non-secret identifiers, loopback URLs, and error diagnostics must remain readable.
	for _, keep := range []string{
		"[Auth] /login-wait: 네이버 로그인 연동 성공 -> 스트리머 '차메' (채널 ID: 1234567890abcdef1234567890abcdef)",
		"[Dock Window] 방송 독 페이지 로드 완료: http://127.0.0.1:8081/<redacted>",
		"[Auth] 시작 시 세션 자동 갱신 실패: 네이버 세션 갱신 실패 (status=200, hops=2, hasAut=true, reason=session-missing)",
		"[Party] 파티 후원 시작 실패 (channel=example, partyNo=123, settingNo=456, status=403)",
	} {
		if got := redactDiagnosticMessage(LogEntry{Message: keep}); got != keep {
			t.Errorf("non-secret context unexpectedly modified:\n want: %s\n  got: %s", keep, got)
		}
	}

	// Multiline tray notification is formatted onto one line without truncating the second line.
	trayMsg := "[Tray Notification] CHZZK OBS Dock: 치지직 OBS 독 서버가 시작되었습니다.\n독 URL: http://localhost:8081"
	gotTray := redactDiagnosticMessage(LogEntry{Message: trayMsg})
	if !strings.Contains(gotTray, "시작되었습니다. | 독 URL: http://localhost:8081") {
		t.Errorf("unexpected tray notification format: %s", gotTray)
	}
}

func BenchmarkDiagnosticSnapshot(b *testing.B) {
	var logger MemoryLogger
	for range 1000 {
		logger.entries = append(logger.entries, LogEntry{Message: "[Party] 파티 후원 시작 실패 (channel=example, partyNo=123, settingNo=123, status=403)"})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		logger.diagnosticSnapshot()
	}
}

func TestDiagnosticLogChildOutput(t *testing.T) {
	// Unknown subprocess outputs remain omitted and consecutive repeats collapse.
	logger := MemoryLogger{entries: []LogEntry{
		{Level: LevelWarn, Message: "[Watchdog] OpenProcess failed: mode=--login-window parentPID=123"},
		{Level: LevelError, Message: "[Subprocess] panic: PrivateMock"},
		{Level: LevelInfo, Message: "[Subprocess] unknown line 1"},
		{Level: LevelInfo, Message: "[Subprocess] unknown line 2"},
		{Level: LevelInfo, Message: "[Subprocess] [Webview Login] 페이지 로드 완료 (NID_SES=PrivateMock)"},
		{Level: LevelInfo, Message: "[Subprocess] [Credentials] CredReadW 실패 (errno=1168)"},
	}}
	got := logger.diagnosticSnapshot()
	if strings.Contains(got, "PrivateMock") {
		t.Fatalf("secret leaked in child output: %s", got)
	}
	for _, want := range []string{
		"[Watchdog] OpenProcess failed: mode=--login-window parentPID=123",
		"[Subprocess] [외부 출력 생략] (x2)",
		"[Subprocess] [Webview Login] 페이지 로드 완료 (NID_SES=[가림])",
		"[Subprocess] [Credentials] CredReadW 실패 (errno=1168)",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in diagnostic snapshot:\n%s", want, got)
		}
	}
	if !strings.Contains(logger.entries[1].Message, "PrivateMock") {
		t.Fatal("raw in-memory entry must not be mutated")
	}
	logger = MemoryLogger{entries: []LogEntry{{Level: LevelInfo, Message: "[Watchdog] OBS Studio 종료"}}}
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
