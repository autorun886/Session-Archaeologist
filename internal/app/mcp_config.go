package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
	"github.com/tailscale/hujson"
	"session-archaeologist/internal/history"
)

const serverName = "session-archaeologist"

func configTarget(o options) (string, error) {
	if !history.IsProvider(o.Client) || o.Client == "openclaw" {
		return "", fmt.Errorf("unsupported MCP client %q; OpenClaw has no native MCP configuration in the reference integration", o.Client)
	}
	if o.Scope != "user" && o.Scope != "project" {
		return "", fmt.Errorf("--scope must be user or project")
	}
	if o.ConfigPath != "" {
		return filepath.Abs(o.ConfigPath)
	}
	if history.IsAdditional(o.Client) {
		return additionalConfigTarget(o)
	}
	project := o.Project
	if project == "" {
		project = "."
	}
	project, e := filepath.Abs(project)
	if e != nil {
		return "", e
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return "", e
	}
	switch o.Client {
	case "cursor":
		if o.Scope == "project" {
			return filepath.Join(project, ".cursor", "mcp.json"), nil
		}
		return filepath.Join(home, ".cursor", "mcp.json"), nil
	case "gemini":
		if o.Scope == "project" {
			return filepath.Join(project, ".gemini", "settings.json"), nil
		}
		return filepath.Join(o.GeminiHome, "settings.json"), nil
	case "grok":
		if o.Scope == "project" {
			return filepath.Join(project, ".grok", "config.toml"), nil
		}
		return filepath.Join(o.GrokHome, "config.toml"), nil
	case "copilot":
		if o.Scope == "project" {
			return "", fmt.Errorf("Copilot CLI uses user MCP configuration; use --scope user or an explicit --config with the client's --additional-mcp-config option")
		}
		return filepath.Join(o.CopilotHome, "mcp-config.json"), nil
	case "codex":
		if o.Scope == "project" {
			return filepath.Join(project, ".codex", "config.toml"), nil
		}
		return filepath.Join(o.CodexHome, "config.toml"), nil
	case "claude":
		if o.Scope == "project" {
			return filepath.Join(project, ".mcp.json"), nil
		}
		if root := os.Getenv("CLAUDE_CONFIG_DIR"); root != "" {
			return filepath.Join(root, ".claude.json"), nil
		}
		return filepath.Join(home, ".claude.json"), nil
	default:
		base := project
		if o.Scope == "user" {
			base = os.Getenv("XDG_CONFIG_HOME")
			if base == "" {
				base = filepath.Join(home, ".config")
			}
			base = filepath.Join(base, "opencode")
		}
		for _, name := range []string{"opencode.jsonc", "opencode.json"} {
			p := filepath.Join(base, name)
			if _, e := os.Stat(p); e == nil {
				return p, nil
			}
		}
		return filepath.Join(base, "opencode.jsonc"), nil
	}
}

func configureOneMCP(ctx context.Context, o options, w io.Writer) error {
	if o.MCPCommand != "install" && o.MCPCommand != "uninstall" {
		return fmt.Errorf("mcp expects install or uninstall, or no subcommand to serve stdio")
	}
	path, e := configTarget(o)
	if e != nil {
		return e
	}
	if info, e := os.Lstat(path); e == nil && (!info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
		return fmt.Errorf("config must be a regular non-symlink file: %s", path)
	}
	before, e := os.ReadFile(path)
	exists := e == nil
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if len(before) > 16<<20 {
		return fmt.Errorf("config exceeds 16 MiB; inspect it before editing")
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	exe, e = filepath.Abs(exe)
	if e != nil {
		return e
	}
	// Register the actual native executable, including npm's bundled binary. No
	// shell, npm shim, or client PATH dependency is needed when the server starts.
	server := map[string]any{"command": exe, "args": mcpLaunchArgs(o)}
	var after []byte
	var changed bool
	if o.Client == "hermes" || o.Client == "dsh" {
		after, changed, e = editYAMLConfig(before, o, server)
	} else if o.Client == "codex" || o.Client == "grok" {
		after, changed, e = editCodexConfig(before, server, o.MCPCommand == "uninstall")
	} else {
		after, changed, e = editJSONConfig(before, o, server)
	}
	if e != nil {
		return fmt.Errorf("config %s: %w", path, e)
	}
	result := map[string]any{"schema_version": schemaVersion, "client": o.Client, "scope": o.Scope, "config": path, "operation": o.MCPCommand, "dry_run": o.DryRun, "changed": changed, "server": serverName, "launcher": server, "next_step": "Reload the client's MCP connection. Project configurations may require client workspace trust or approval."}
	if changed && !o.DryRun {
		if e = ctx.Err(); e != nil {
			return e
		}
		backup, e := replaceConfig(path, before, after, exists)
		if e != nil {
			return e
		}
		if backup != "" {
			result["backup"] = backup
		}
	}
	return writeJSON(w, result)
}

func editJSONConfig(before []byte, o options, server map[string]any) ([]byte, bool, error) {
	if o.Client == "agy" {
		server = map[string]any{"command": server["command"], "args": server["args"], "disabled": false}
	}
	if o.Client == "pi" || o.Client == "omp" || o.Client == "kimi" || o.Client == "mcode" || o.Client == "zcode" {
		server = map[string]any{"command": server["command"], "args": server["args"], "enabled": true}
	}
	if o.Client == "codebuddy" || o.Client == "workbuddy" {
		server = map[string]any{"command": server["command"], "args": server["args"], "type": "stdio", "disabled": false}
	}
	if o.Client == "copilot" {
		server = map[string]any{"type": "local", "command": server["command"], "args": server["args"], "tools": []string{"*"}}
	}
	// hujson retains and edits slices of its input. Keep the original bytes
	// intact for the concurrency check and exact backup.
	input := bytes.Clone(before)
	if len(bytes.TrimSpace(input)) == 0 {
		input = []byte("{}")
	}
	v, e := hujson.Parse(bytes.TrimPrefix(input, []byte{0xef, 0xbb, 0xbf}))
	if e != nil {
		return nil, false, e
	}
	if _, ok := v.Value.(*hujson.Object); !ok {
		return nil, false, fmt.Errorf("expected a JSON object")
	}
	parent := "/mcpServers"
	if o.Client == "opencode" {
		format := o.OpenCodeFormat
		if format != "auto" && format != "v1" && format != "v2" {
			return nil, false, fmt.Errorf("--opencode-format must be auto, v1 or v2")
		}
		if format == "auto" {
			format = "v2"
			if m := v.Find("/mcp"); m != nil && v.Find("/mcp/servers") == nil {
				copy := m.Clone()
				copy.Standardize()
				var entries map[string]json.RawMessage
				if json.Unmarshal(copy.Pack(), &entries) == nil {
					for _, raw := range entries {
						var entry struct{ Type string }
						if json.Unmarshal(raw, &entry) == nil && (entry.Type == "local" || entry.Type == "remote") {
							format = "v1"
							break
						}
					}
				}
			}
		}
		parent = "/mcp"
		if format == "v2" {
			parent += "/servers"
		}
		launchArgs, ok := server["args"].([]string)
		if !ok {
			launchArgs = []string{"mcp"}
		}
		command := append([]string{server["command"].(string)}, launchArgs...)
		server = map[string]any{"type": "local", "command": command}
		if format == "v1" {
			server["enabled"] = true
		}
	}
	ptr := parent + "/" + serverName
	current := v.Find(ptr)
	if o.MCPCommand == "uninstall" && current == nil {
		return before, false, nil
	}
	listsChanged := false
	patch := func(op, path string, value any) error {
		p := map[string]any{"op": op, "path": path}
		if op != "remove" {
			p["value"] = value
		}
		b, e := json.Marshal([]any{p})
		if e != nil {
			return e
		}
		return v.Patch(b)
	}
	if o.Client == "omp" {
		for _, key := range []string{"disabledServers", "enabledServers"} {
			if node := v.Find("/" + key); node != nil {
				copy := node.Clone()
				copy.Standardize()
				var list []string
				if e := json.Unmarshal(copy.Pack(), &list); e != nil {
					return nil, false, fmt.Errorf("%s must be an array of names", key)
				}
				updated := []string{}
				for _, name := range list {
					if name != serverName {
						updated = append(updated, name)
					}
				}
				if len(updated) != len(list) {
					if e := patch("replace", "/"+key, updated); e != nil {
						return nil, false, e
					}
					listsChanged = true
				}
			}
		}
	}
	if o.MCPCommand == "uninstall" {
		if e = patch("remove", ptr, nil); e != nil {
			return nil, false, e
		}
	} else {
		for _, p := range []string{"/mcp", "/mcp/servers", "/mcpServers"} {
			if p == parent || strings.HasPrefix(parent, p+"/") {
				if found := v.Find(p); found == nil {
					if e = patch("add", p, map[string]any{}); e != nil {
						return nil, false, e
					}
				} else if _, ok := found.Value.(*hujson.Object); !ok {
					return nil, false, fmt.Errorf("%s must be an object", p)
				}
			}
		}
		// Preserve unrelated options on an existing registration.
		merged := map[string]any{}
		if current != nil {
			copy := current.Clone()
			copy.Standardize()
			if e = json.Unmarshal(copy.Pack(), &merged); e != nil || merged == nil {
				return nil, false, fmt.Errorf("existing server must be an object")
			}
		}
		for k, val := range server {
			if o.Client == "copilot" && k == "tools" && merged[k] != nil {
				continue
			}
			merged[k] = val
		}
		if history.IsAdditional(o.Client) {
			for _, k := range []string{"url", "headers", "transport"} {
				delete(merged, k)
			}
			if o.Client == "kimi" {
				delete(merged, "type")
			}
			if o.Client == "agy" {
				delete(merged, "enabled")
				delete(merged, "type")
				delete(merged, "serverUrl")
			}
		}
		if current != nil {
			copy := current.Clone()
			copy.Standardize()
			var old any
			json.Unmarshal(copy.Pack(), &old)
			encoded, _ := json.Marshal(merged)
			var updated any
			json.Unmarshal(encoded, &updated)
			if !listsChanged && reflect.DeepEqual(old, updated) {
				return before, false, nil
			}
		}
		if e = patch("add", ptr, merged); e != nil {
			return nil, false, e
		}
	}
	v.Format()
	return v.Pack(), true, nil
}

// Use the TOML parser's real table expressions rather than matching apparent
// headers inside multiline strings. All unrelated text and comments are retained.
func editCodexConfig(before []byte, server map[string]any, remove bool) ([]byte, bool, error) {
	input := bytes.TrimPrefix(before, []byte{0xef, 0xbb, 0xbf})
	var root map[string]any
	if e := toml.Unmarshal(input, &root); e != nil {
		return nil, false, e
	}
	var existing map[string]any
	if group, ok := root["mcp_servers"].(map[string]any); ok {
		if value, ok := group[serverName]; ok {
			existing, ok = value.(map[string]any)
			if !ok {
				return nil, false, fmt.Errorf("existing server must be a table")
			}
		}
	}
	if existing == nil && remove {
		return before, false, nil
	}
	merged := map[string]any{}
	for k, v := range existing {
		merged[k] = v
	}
	for k, v := range server {
		merged[k] = v
	}
	if !remove && existing != nil {
		a, _ := json.Marshal(existing)
		b, _ := json.Marshal(merged)
		if bytes.Equal(a, b) {
			return before, false, nil
		}
	}
	type section struct {
		start  int
		target bool
	}
	sections := []section{}
	var p unstable.Parser
	p.Reset(input)
	for p.NextExpression() {
		node := p.Expression()
		if node.Kind != unstable.Table && node.Kind != unstable.ArrayTable {
			continue
		}
		keys := []string{}
		it := node.Key()
		offset := -1
		for it.Next() {
			n := it.Node()
			keys = append(keys, string(n.Data))
			if offset < 0 {
				offset = int(n.Raw.Offset)
			}
		}
		if offset < 0 {
			continue
		}
		start := bytes.LastIndexByte(input[:offset], '\n') + 1
		target := len(keys) >= 2 && keys[0] == "mcp_servers" && keys[1] == serverName
		sections = append(sections, section{start, target})
	}
	if e := p.Error(); e != nil {
		return nil, false, e
	}
	var out bytes.Buffer
	cursor := 0
	found := false
	for i, s := range sections {
		if !s.target {
			continue
		}
		found = true
		end := len(input)
		if i+1 < len(sections) {
			end = sections[i+1].start
		}
		out.Write(input[cursor:s.start])
		cursor = end
	}
	if existing != nil && !found {
		return nil, false, fmt.Errorf("server uses inline/dotted TOML; convert it to [mcp_servers.%s] before editing", serverName)
	}
	out.Write(input[cursor:])
	if !remove {
		body, e := toml.Marshal(map[string]any{"mcp_servers": map[string]any{serverName: merged}})
		if e != nil {
			return nil, false, e
		}
		if out.Len() > 0 && !bytes.HasSuffix(out.Bytes(), []byte("\n")) {
			out.WriteByte('\n')
		}
		out.WriteByte('\n')
		// Append only the child table: re-declaring an existing explicit parent
		// [mcp_servers] is invalid TOML.
		body = bytes.TrimPrefix(body, []byte("[mcp_servers]\n"))
		out.Write(body)
	}
	var check map[string]any
	if e := toml.Unmarshal(out.Bytes(), &check); e != nil {
		return nil, false, e
	}
	return out.Bytes(), true, nil
}

func replaceConfig(path string, before, after []byte, exists bool) (string, error) {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return "", e
	}
	lock, e := os.OpenFile(path+".sa-lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return "", fmt.Errorf("config edit lock: %w (if an interrupted edit left .sa-lock, remove that lock after checking no edit is running)", e)
	}
	defer func() { lock.Close(); os.Remove(path + ".sa-lock") }()
	if info, e := os.Lstat(path); e == nil && (!info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
		return "", fmt.Errorf("config changed into a non-regular file; retry")
	}
	mode := os.FileMode(0600)
	if exists {
		info, e := os.Stat(path)
		if e != nil {
			return "", e
		}
		mode = info.Mode().Perm()
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".sa-config-*")
	if e != nil {
		return "", e
	}
	temp := f.Name()
	defer os.Remove(temp)
	if e = f.Chmod(mode); e == nil {
		_, e = f.Write(after)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return "", e
	}
	current, re := os.ReadFile(path)
	if exists && (re != nil || !bytes.Equal(before, current)) || !exists && !os.IsNotExist(re) {
		return "", fmt.Errorf("config changed during editing; retry")
	}
	backup := ""
	if exists {
		backup = path + ".sa-backup-" + time.Now().UTC().Format("20060102T150405.000000000Z")
		b, e := os.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", e
		}
		_, e = b.Write(before)
		ce := b.Close()
		if e == nil {
			e = ce
		}
		if e != nil {
			return "", e
		}
	}
	if e = os.Rename(temp, path); e != nil {
		return backup, e
	}
	return backup, nil
}
