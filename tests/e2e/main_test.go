//go:build windows && e2e

package e2e

import (
	"os"
	"testing"

	"chzzk-dock/internal/core"
	"chzzk-dock/internal/app"
	"chzzk-dock/internal/testenv"
)

func TestMain(m *testing.M) {
	core.UseInMemorySessions()
	os.Exit(testenv.Run(m))
}

func seedTestSessions(t *testing.T, srv *app.Server, sessions ...core.SessionToken) {
	t.Helper()
	target := "ChzzkDockTests/" + t.Name()
	t.Setenv("CHZZK_CRED_TARGET", target)
	if core.GetTargetName() != target || len(core.CredReadSessions(target)) != 0 {
		t.Fatal("expected an empty test credential target")
	}
	core.InvalidateConfigCache()
	t.Cleanup(func() {
		if srv != nil {
			srv.SetCachedActiveChannelId("")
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
