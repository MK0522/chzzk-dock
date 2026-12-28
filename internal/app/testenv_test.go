package app

import (
	"os"
	"testing"

	"chzzk-dock/internal/core"
	"chzzk-dock/internal/testenv"
)

func TestMain(m *testing.M) {
	core.UseInMemorySessions()
	os.Exit(testenv.Run(m))
}

func newTestServer(t *testing.T, opts ...func(*ServerConfig)) *Server {
	t.Helper()
	cfg := ServerConfig{
		Resources: os.DirFS("../.."),
		Port:      DEFAULT_HTTP_PORT,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	s := NewServer(cfg)
	t.Cleanup(s.Close)
	return s
}

func seedTestSessions(t *testing.T, s *Server, sessions ...core.SessionToken) {
	t.Helper()
	target := "ChzzkDockTests/" + t.Name()
	t.Setenv("CHZZK_CRED_TARGET", target)
	if core.GetTargetName() != target || len(core.CredReadSessions(target)) != 0 {
		t.Fatal("expected an empty test credential target")
	}
	core.InvalidateConfigCache()
	t.Cleanup(func() {
		if s != nil {
			s.SetCachedActiveChannelId("")
		}
		core.CredDelete(target)
		core.InvalidateConfigCache()
		if len(core.CredReadSessions(target)) != 0 {
			t.Error("test session cleanup failed")
		}
	})
	if !core.CredWriteSessions(target, sessions) {
		t.Fatal("cannot seed isolated test sessions")
	}
}

func setupIsolatedConfig(t *testing.T, s *Server, channelID string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	seedTestSessions(t, s, core.SessionToken{NidAut: "test-aut", NidSes: "test-ses"})
	s.SetCachedActiveChannelId(channelID)
}

func TestSessionIsolation(t *testing.T) {
	const first, second = "ChzzkDockTests/first", "ChzzkDockTests/second"
	want := core.SessionToken{NidAut: "fixture", NidSes: "fixture"}
	t.Cleanup(func() { core.CredDelete(first); core.CredDelete(second); core.InvalidateConfigCache() })
	input := []core.SessionToken{want}
	if !core.CredWriteSessions(first, input) {
		t.Fatal("fixture write failed")
	}
	input[0] = core.SessionToken{}
	got := core.CredReadSessions(first)
	if len(got) != 1 || got[0] != want {
		t.Fatal("session store retained the caller's slice")
	}
	got[0] = core.SessionToken{}
	t.Setenv("CHZZK_CRED_TARGET", second)
	core.InvalidateConfigCache()
	if _, ok := core.SaveConfig(map[string]any{"nid_aut": "other", "nid_ses": "other"}); !ok || !core.ClearConfig() {
		t.Fatal("isolated logout failed")
	}
	if len(core.CredReadSessions(second)) != 0 {
		t.Fatal("logout left a session behind")
	}
	if got := core.CredReadSessions(first); len(got) != 1 || got[0] != want {
		t.Fatal("logout changed a different target")
	}
}
