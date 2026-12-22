package app

import (
	"os"
	"runtime"
	"runtime/debug"
)

// Version is supplied by release builds; the response schema is versioned independently.
var Version = "dev"

func versionInfo() map[string]any {
	v := map[string]any{"name": "session-archaeologist", "version": Version, "schema_version": schemaVersion, "platform": runtime.GOOS, "arch": runtime.GOARCH, "go_version": runtime.Version()}
	if executable, err := os.Executable(); err == nil {
		v["executable"] = executable
	}
	v["pid"] = os.Getpid()
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				v["revision"] = s.Value
			}
		}
	}
	return v
}
