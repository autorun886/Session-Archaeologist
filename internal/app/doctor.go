package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pelletier/go-toml/v2"
	"github.com/tailscale/hujson"
	"session-archaeologist/internal/cache"
	"session-archaeologist/internal/history"
)

type diagnostic struct {
	Check      string `json:"check"`
	Status     string `json:"status"`
	Path       string `json:"path,omitempty"`
	Detail     string `json:"detail"`
	Suggestion string `json:"suggestion,omitempty"`
}

func runDoctor(ctx context.Context, o options, w io.Writer) error {
	checks := []diagnostic{}
	available := 0
	add := func(check, status, path, detail, suggestion string) {
		checks = append(checks, diagnostic{check, status, path, detail, suggestion})
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	add("executable", "ok", exe, "Native executable is running; MCP registration uses this absolute path.", "")
	for _, source := range []struct {
		name, path string
		database   bool
	}{{"opencode", o.DB, true}, {"codex", filepath.Join(o.CodexHome, "sessions"), false}, {"codex_archived", filepath.Join(o.CodexHome, "archived_sessions"), false}, {"claude", filepath.Join(o.ClaudeHome, "projects"), false}, {"cursor", o.CursorHome, false}, {"copilot", filepath.Join(o.CopilotHome, "session-state"), false}, {"gemini", filepath.Join(o.GeminiHome, "tmp"), false}, {"grok", filepath.Join(o.GrokHome, "sessions"), false}} {
		if e = ctx.Err(); e != nil {
			return e
		}
		info, e := os.Stat(source.path)
		if os.IsNotExist(e) {
			add(source.name, "missing", source.path, "Source is absent; optional when using another provider.", "Override --db, --codex-home, --claude-home, or select a JSONL file with --source.")
			continue
		}
		if e != nil {
			add(source.name, "error", source.path, e.Error(), "Check filesystem read permissions.")
			continue
		}
		if source.name == "cursor" && info.Mode().IsRegular() {
			e = history.ProbeCursor(ctx, source.path)
		} else if source.database {
			if !info.Mode().IsRegular() {
				e = fmt.Errorf("expected a regular SQLite database")
			} else {
				e = history.ProbeOpenCode(ctx, source.path)
			}
		} else {
			if !info.IsDir() {
				e = fmt.Errorf("expected a directory")
			} else {
				var f *os.File
				f, e = os.Open(source.path)
				if e == nil {
					_, e = f.Readdirnames(1)
					if e == io.EOF {
						e = nil
					}
					f.Close()
				}
			}
		}
		if e != nil {
			add(source.name, "error", source.path, e.Error(), "Check source location, read permissions and supported history format.")
		} else {
			available++
			add(source.name, "ok", source.path, "Readable source; no history contents were printed.", "")
		}
	}
	manager, e := cache.New(o.CacheSettings.config())
	if e != nil {
		add("cache", "error", o.CacheDir, e.Error(), "Use --cache-dir with a dedicated directory, or --cache off.")
	} else if status, e := manager.Status(); e != nil {
		add("cache", "warning", o.CacheDir, e.Error(), "Select a dedicated --cache-dir; use sa cache status to inspect it.")
	} else {
		add("cache", "ok", o.CacheDir, fmt.Sprintf("%d entries, %d disk bytes; initialized=%t; query cache=%s", status.Entries, status.DiskBytes, status.Initialized, o.CacheMode), "")
	}
	clients := []string{"codex", "claude", "opencode", "cursor", "copilot", "gemini", "grok"}
	if o.Client != "" {
		clients = []string{o.Client}
	}
	for _, client := range clients {
		c := o
		c.Client = client
		path, e := configTarget(c)
		if e != nil {
			add(client+"_mcp", "warning", "", e.Error(), "Use a supported scope or provide --config.")
			continue
		}
		data, e := os.ReadFile(path)
		if os.IsNotExist(e) {
			add(client+"_mcp", "missing", path, "No client configuration at this scope.", "Run sa mcp install --client "+client+" --scope "+o.Scope)
			continue
		}
		if e != nil {
			add(client+"_mcp", "error", path, e.Error(), "Check configuration read permissions.")
			continue
		}
		registered, e := hasMCPRegistration(client, data)
		if e != nil {
			add(client+"_mcp", "error", path, e.Error(), "Repair configuration syntax before installing MCP.")
		} else if registered {
			add(client+"_mcp", "ok", path, "Session Archaeologist registration exists; use --check-mcp to test this executable's stdio tools.", "")
		} else {
			add(client+"_mcp", "missing", path, "Config is readable; Session Archaeologist is not registered at this scope.", "Run sa mcp install --client "+client+" --scope "+o.Scope)
		}
	}
	if o.CheckMCP {
		count, e := probeMCP(ctx, exe, o.CacheDir)
		if e != nil {
			add("mcp_stdio", "error", exe, e.Error(), "Verify executable access and run sa mcp directly from the same environment.")
		} else {
			add("mcp_stdio", "ok", exe, fmt.Sprintf("Handshake succeeded; %d tools available; clean connection close.", count), "")
		}
	}
	ok := available > 0
	for _, v := range checks {
		if v.Status == "error" {
			ok = false
		}
	}
	return writeJSON(w, map[string]any{"schema_version": schemaVersion, "version": versionInfo(), "ok": ok, "readable_sources": available, "checks": checks, "next_step": "Use sa sessions --recent 20 to find histories; sa mcp install --client CLIENT registers MCP. Missing optional providers are normal."})
}

func hasMCPRegistration(client string, data []byte) (bool, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	var root map[string]any
	if client == "codex" || client == "grok" {
		if e := toml.Unmarshal(data, &root); e != nil {
			return false, e
		}
		group, _ := root["mcp_servers"].(map[string]any)
		_, ok := group[serverName]
		return ok, nil
	}
	v, e := hujson.Parse(data)
	if e != nil {
		return false, e
	}
	v.Standardize()
	if e = json.Unmarshal(v.Pack(), &root); e != nil {
		return false, e
	}
	if root == nil {
		return false, fmt.Errorf("expected a configuration object")
	}
	if client == "claude" || client == "cursor" || client == "copilot" || client == "gemini" {
		return v.Find("/mcpServers/"+serverName) != nil, nil
	}
	return v.Find("/mcp/servers/"+serverName) != nil || v.Find("/mcp/"+serverName) != nil, nil
}

func probeMCP(parent context.Context, exe, cacheDir string) (int, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, exe, "mcp", "--cache", "off", "--cache-dir", cacheDir)
	client := mcp.NewClient(&mcp.Implementation{Name: "sa-doctor", Version: Version}, nil)
	session, e := client.Connect(ctx, &mcp.CommandTransport{Command: command}, nil)
	if e != nil {
		return 0, e
	}
	tools, e := session.ListTools(ctx, nil)
	closeErr := session.Close()
	if e != nil {
		return 0, e
	}
	if closeErr != nil {
		return 0, closeErr
	}
	return len(tools.Tools), nil
}
