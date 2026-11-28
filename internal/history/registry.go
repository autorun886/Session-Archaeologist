package history

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Providers is the ordered public provider vocabulary shared by CLI and MCP.
func Providers() []string {
	return strings.Fields("opencode codex claude cursor copilot gemini grok agy codebuddy dsh hermes kimi mcode omp openclaw pi workbuddy zcode")
}
func ExtendedProviders() []string { return Providers()[3:] }
func IsProvider(p string) bool {
	for _, v := range Providers() {
		if normalizeProvider(p) == v {
			return true
		}
	}
	return false
}
func ProviderName(p string) string { return normalizeProvider(p) }

// AdditionalRoots resolves native homes. Explicit provider-home values always win.
func AdditionalRoots() map[string]string {
	home, _ := os.UserHomeDir()
	env := func(k, fallback string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return fallback
	}
	hermes := filepath.Join(home, ".hermes")
	if runtime.GOOS == "windows" {
		hermes = filepath.Join(env("LOCALAPPDATA", filepath.Join(home, "AppData", "Local")), "hermes")
	}
	pi := env("PI_CODING_AGENT_DIR", filepath.Join(home, ".pi", "agent"))
	omp := filepath.Join(home, env("PI_CONFIG_DIR", ".omp"), "agent")
	profile := env("OMP_PROFILE", os.Getenv("PI_PROFILE"))
	if profile != "" && profile != "default" && filepath.Base(profile) == profile && profile != ".." {
		omp = filepath.Join(home, env("PI_CONFIG_DIR", ".omp"), "profiles", profile, "agent")
	} else if override := os.Getenv("PI_CODING_AGENT_DIR"); override != "" {
		inherited := os.Getenv("PI_PROFILE")
		derived := filepath.Join(home, env("PI_CONFIG_DIR", ".omp"), "profiles", inherited, "agent")
		if inherited == "" || override != derived {
			omp = override
		}
	}
	return map[string]string{
		"agy": filepath.Join(home, ".gemini"), "codebuddy": env("CODEBUDDY_CONFIG_DIR", filepath.Join(home, ".codebuddy")),
		"dsh": env("DSH_HOME", filepath.Join(home, ".dsh")), "hermes": env("HERMES_HOME", hermes),
		"kimi": env("KIMI_CODE_HOME", filepath.Join(home, ".kimi-code")), "mcode": env("MINIMAX_DATA_DIR", env("MAVIS_DATA_DIR", filepath.Join(home, ".minimax"))),
		"omp": omp, "openclaw": env("OPENCLAW_STATE_DIR", filepath.Join(home, ".openclaw")), "pi": pi,
		"workbuddy": env("WORKBUDDY_CONFIG_DIR", filepath.Join(home, ".workbuddy")), "zcode": filepath.Join(home, ".zcode"),
	}
}
