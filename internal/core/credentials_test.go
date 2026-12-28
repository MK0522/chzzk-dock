package core

import (
	"fmt"
	"sync"
	"testing"
)

func TestCredentialsConcurrentReadModifyWrite(t *testing.T) {
	UseInMemorySessions()
	t.Setenv("CHZZK_CRED_TARGET", "ChzzkObsDock/TestConcurrent")
	t.Cleanup(func() {
		CredDelete(GetTargetName())
		InvalidateConfigCache()
	})

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(id int) {
			defer wg.Done()
			_, ok := SaveConfig(map[string]any{
				"nid_aut": fmt.Sprintf("aut-%02d", id),
				"nid_ses": fmt.Sprintf("ses-%02d", id),
			})
			if !ok {
				t.Errorf("SaveConfig failed for worker %d", id)
			}
		}(i)
	}
	wg.Wait()

	cfg := LoadConfig()
	if len(cfg.Sessions) != workers {
		t.Fatalf("expected %d distinct sessions without lost updates, got %d", workers, len(cfg.Sessions))
	}

	// Mutate returned slice and confirm LoadConfig returns independent copies.
	origFirst := cfg.Sessions[0]
	cfg.Sessions[0] = SessionToken{NidAut: "mutated", NidSes: "mutated"}
	fresh := LoadConfig()
	if fresh.Sessions[0] != origFirst {
		t.Fatalf("LoadConfig leaked shared slice: got %+v, want %+v", fresh.Sessions[0], origFirst)
	}

	// Concurrent mix of reads, switches, replacements, and saves under -race.
	wg.Add(workers)
	for i := range workers {
		go func(id int) {
			defer wg.Done()
			for step := range 20 {
				c := LoadConfig()
				if len(c.Sessions) > 0 {
					c.Sessions[0].NidAut = "caller-mutated"
				}
				switch step % 4 {
				case 0:
					SwitchSession(id%max(1, len(c.Sessions)), nil)
				case 1:
					ReplaceSessionTokens(fmt.Sprintf("aut-%02d", id), "", fmt.Sprintf("aut-%02d", id), fmt.Sprintf("ses-%02d-%d", id, step), false)
				case 2:
					SaveConfig(map[string]any{
						"nid_aut": fmt.Sprintf("aut-%02d", id),
						"nid_ses": fmt.Sprintf("ses-%02d-%d", id, step),
					})
				case 3:
					_ = LoadConfig()
				}
			}
		}(i)
	}
	wg.Wait()

	// Remove all sessions safely.
	for range 200 {
		if len(LoadConfig().Sessions) == 0 {
			break
		}
		RemoveSession(0)
	}
	if got := len(LoadConfig().Sessions); got != 0 {
		t.Fatalf("expected 0 sessions after removal, got %d", got)
	}
}
