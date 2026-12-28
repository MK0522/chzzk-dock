//go:build windows

package obs

import (
	"os"
	"testing"

	"chzzk-dock/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }
