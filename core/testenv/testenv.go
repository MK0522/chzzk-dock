// Package testenv isolates the Windows state shared by dock test binaries.
package testenv

import (
	"os"
	"path/filepath"
	"testing"
)

// Run keeps helper processes in their parent's sandbox. They may override
// LOCALAPPDATA to share a specific fixture across multiple invocations.
func Run(m *testing.M) int {
	// Both updater suites copy their test binary as a mock installer.
	// Never run the suite recursively when the updater launches that copy.
	if len(os.Args) > 1 && os.Args[1] == "/SILENT" {
		return 0
	}
	if os.Getenv("CHZZK_TEST_PARENT") != "" && (os.Getenv("CHZZK_SETTINGS_TEST_CHILD") == "1" ||
		os.Getenv("CHZZK_E2E_ROLE") != "" || os.Getenv("CHZZK_AUTH_TEST_ROLE") != "" ||
		os.Getenv("CHZZK_TEST_PROCESS_ROLE") != "" || os.Getenv("CHZZK_OVERLAY_TEST") == "1" ||
		os.Getenv("CHZZK_TEST_WARM_CLASS") != "") {
		return m.Run()
	}
	dir, err := os.MkdirTemp("", "dock-tests-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	for _, key := range []string{"LOCALAPPDATA", "APPDATA", "TEMP", "TMP", "CHZZK_TEST_PARENT"} {
		if err := os.Setenv(key, dir); err != nil {
			panic(err)
		}
	}
	if err := os.Setenv("CHZZK_CRED_TARGET", "ChzzkDockTests/"+filepath.Base(dir)); err != nil {
		panic(err)
	}
	return m.Run()
}
