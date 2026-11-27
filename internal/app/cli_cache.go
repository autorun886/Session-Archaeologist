package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"session-archaeologist/internal/cache"
	"session-archaeologist/internal/history"
)

type CacheSettings struct {
	CacheMode, CacheDir                                                     string
	CacheMaxMB, CacheMemoryMB, CacheEntryMB, CacheTTLHours, CacheMaxEntries int
	Profile                                                                 bool
}

func cacheDefaults() CacheSettings {
	dir := os.Getenv("SA_CACHE_DIR")
	if dir == "" {
		root, e := os.UserCacheDir()
		if e != nil {
			root = os.TempDir()
		}
		dir = filepath.Join(root, "SessionArchaeologist", "cache")
	}
	return CacheSettings{"auto", dir, 128, 16, 8, 168, 256, false}
}
func withCache(from, to options) options {
	to.MCP = from.MCP
	to.CacheSettings = from.CacheSettings
	to.SourceSettings = from.SourceSettings
	return to
}
func (s CacheSettings) config() cache.Config {
	return cache.Config{Dir: s.CacheDir, DiskBytes: int64(s.CacheMaxMB) << 20, MemoryBytes: int64(s.CacheMemoryMB) << 20, EntryBytes: int64(s.CacheEntryMB) << 20, MaxEntries: s.CacheMaxEntries, TTL: time.Duration(s.CacheTTLHours) * time.Hour}
}
func (s CacheSettings) validate() error {
	if s.CacheMode != "auto" && s.CacheMode != "off" {
		return fmt.Errorf("--cache must be auto or off")
	}
	if s.CacheMaxMB < 1 || s.CacheMaxMB > 1<<20 || s.CacheMemoryMB < 0 || s.CacheMemoryMB > 1<<20 || s.CacheEntryMB < 1 || s.CacheEntryMB > 1<<20 || s.CacheTTLHours < 1 || s.CacheTTLHours > 87600 || s.CacheMaxEntries < 1 || s.CacheMaxEntries > 1000000 {
		return fmt.Errorf("invalid cache limits (sizes in MiB; memory 0 disables memory cache)")
	}
	return nil
}

// manageCache is shared by the CLI and the MCP cache tools.
func manageCache(manager *cache.Manager, operation string) (cache.Status, error) {
	switch operation {
	case "status":
		return manager.Status()
	case "prune":
		return manager.Prune()
	case "clear":
		return manager.Clear()
	default:
		return cache.Status{}, fmt.Errorf("unknown cache operation %q", operation)
	}
}
func emitProfile(start time.Time, before runtime.MemStats, r history.Access, c *cache.Manager, cacheError error) {
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	v := map[string]any{"event": "profile", "elapsed_ms": float64(time.Since(start).Microseconds()) / 1000, "allocated_bytes": after.TotalAlloc - before.TotalAlloc, "heap_in_use_bytes": after.HeapInuse}
	if r != nil {
		v["loading"] = r.Metrics()
	}
	if c != nil {
		v["cache"] = c.Stats()
	}
	if cacheError != nil {
		v["cache_warning"] = cacheError.Error()
	}
	_ = json.NewEncoder(os.Stderr).Encode(v)
}
