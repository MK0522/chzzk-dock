package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRemoteDiagnostics(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := filepath.Join(GetLogDir(), "remote")
	prev := appLogger
	appLogger = &MemoryLogger{}
	t.Cleanup(func() { appLogger = prev })
	if err := InitSessionLog(); err != nil {
		t.Fatal(err)
	}
	defer FinalizeSessionLog()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("empty diagnosis must not create the remote log folder")
	}
	LogInfo("private-system-log")
	for _, tc := range []struct {
		code   int
		action string
	}{
		{200, "SKIP"}, {409, "private-action"}, {206, "TTS"}, {502, "PLAY"}, {0, "STOP"}, {201, "IGNORE"},
	} {
		req := httptest.NewRequest("POST", "/route?token=private-query", strings.NewReader("private-body"))
		req.Header.Set("Cookie", "private-cookie")
		if tc.code == 201 {
			ctx, cancel := context.WithCancel(req.Context())
			cancel()
			req = req.WithContext(ctx)
		}
		rr := httptest.NewRecorder()
		WithRemoteDiagnostics("POST /chzzkdock/remote/command", func(w http.ResponseWriter, r *http.Request) {
			SetRemoteAction(w, tc.action)
			if tc.code == 0 {
				return
			}
			w.WriteHeader(tc.code)
			_, _ = w.Write([]byte("private-response"))
		})(rr, req)
		if tc.code != 0 && (rr.Code != tc.code || rr.Body.String() != "private-response") {
			t.Fatal("handler response changed")
		}
	}
	RemoteFeedEvent("SESSION_FAILED", 403, 3*time.Second)
	RemoteFeedEvent("private-socket", 403, time.Second)
	for _, tc := range []struct {
		body string
		want int
	}{
		{`"SKIP_DISABLED"`, 204},
		{`"private-input"`, 400},
		{`{"code":"STATE_FAILED","payload":"private-other"}`, 400},
		{`"VOLUME_DISABLED" "private-trailing"`, 400},
		{`"ACTION_FAILED"` + strings.Repeat(" ", 64), 400},
	} {
		rr := httptest.NewRecorder()
		HandleRemoteDiagnostic(rr, httptest.NewRequest("POST", "/", strings.NewReader(tc.body)))
		if rr.Code != tc.want {
			t.Fatalf("got %d, want %d", rr.Code, tc.want)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "remote.log"))
	if err != nil {
		t.Fatal(err)
	}
	trace := string(raw)
	if strings.Contains(trace, "private") || strings.Contains(trace, "http://") || strings.Contains(trace, "://") {
		t.Fatal("request, payload, URL or general logs leaked")
	}
	for _, part := range []string{"command RECEIVED", "command.SKIP RESPONSE http=200", "HTTP_ERROR http=409", "command.TTS PARTIAL", "command.PLAY HTTP_ERROR http=502", "command.STOP NO_RESPONSE", "command.IGNORE CANCELED", "feed SESSION_FAILED http=403 retry_ms=3000", "ui SKIP_DISABLED"} {
		if !strings.Contains(trace, part) {
			t.Errorf("missing %q", part)
		}
	}
}

func TestRemoteLogRotation(t *testing.T) {
	dir := t.TempDir()
	for i := range 4 {
		if err := appendRemoteLog(dir, fmt.Sprint(i)+strings.Repeat("x", remoteLogLimit/2)); err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatal("rotation count", files, err)
	}
	for file, want := range map[string]byte{"remote.log": '3', "remote-previous.log": '2'} {
		body, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || len(body) == 0 || len(body) > remoteLogLimit || body[0] != want {
			t.Fatalf("rotation %s: %v", file, err)
		}
	}
}

func TestRemoteLogParallel(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	prev := appLogger
	appLogger = &MemoryLogger{}
	t.Cleanup(func() { appLogger = prev })
	if err := InitSessionLog(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() { defer wg.Done(); RemoteFeedEvent("DISCONNECTED", 0, 6*time.Second) }()
	}
	wg.Wait()
	FinalizeSessionLog()
	raw, err := os.ReadFile(filepath.Join(GetLogDir(), "remote", "remote.log"))
	if err != nil || strings.Count(string(raw), "DISCONNECTED http=0 retry_ms=6000\n") != 20 {
		t.Fatal("lost records", err)
	}
	rr := httptest.NewRecorder()
	HandleRemoteDiagnostic(rr, httptest.NewRequest("POST", "/", strings.NewReader(`"ACTION_FAILED"`)))
	if rr.Code != 503 {
		t.Fatal("inactive logger returned false success")
	}
}
