package party

import (
	"os"
	"path/filepath"
	"sync"
)

type partyConfig struct {
	dataDir func() string
	logInfo func(string, ...any)
	logWarn func(string, ...any)
}

var (
	cfgMu sync.RWMutex
	cfg   partyConfig
)

// Configure injects runtime data directory and logging hooks without importing internal/core.
func Configure(dataDir func() string, logInfoFn, logWarnFn func(string, ...any)) {
	cfgMu.Lock()
	cfg = partyConfig{
		dataDir: dataDir,
		logInfo: logInfoFn,
		logWarn: logWarnFn,
	}
	cfgMu.Unlock()
}

func partyDataDir() string {
	cfgMu.RLock()
	fn := cfg.dataDir
	cfgMu.RUnlock()
	if fn != nil {
		return fn()
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "ChzzkObsDock")
}

func logInfo(format string, args ...any) {
	cfgMu.RLock()
	fn := cfg.logInfo
	cfgMu.RUnlock()
	if fn != nil {
		fn(format, args...)
	}
}

func logWarn(format string, args ...any) {
	cfgMu.RLock()
	fn := cfg.logWarn
	cfgMu.RUnlock()
	if fn != nil {
		fn(format, args...)
	}
}
