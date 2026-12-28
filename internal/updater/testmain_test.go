//go:build windows

package updater

import (
	"os"
	"testing"

	"chzzk-dock/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }
