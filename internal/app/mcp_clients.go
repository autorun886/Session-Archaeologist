package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"session-archaeologist/internal/history"
	"sort"

	"gopkg.in/yaml.v3"
)

func mcpLaunchArgs(o options) []string {
	args := []string{"mcp"}
	keys := []string{}
	for p := range o.ProviderHomes {
		keys = append(keys, p)
	}
	sort.Strings(keys)
	for _, p := range keys {
		args = append(args, "--provider-home", p+"="+o.ProviderHomes[p])
	}
	defaults := sourceDefaults()
	for _, pair := range [][3]string{{"--codex-home", o.CodexHome, defaults.CodexHome}, {"--claude-home", o.ClaudeHome, defaults.ClaudeHome}, {"--cursor-home", o.CursorHome, defaults.CursorHome}, {"--copilot-home", o.CopilotHome, defaults.CopilotHome}, {"--gemini-home", o.GeminiHome, defaults.GeminiHome}, {"--grok-home", o.GrokHome, defaults.GrokHome}} {
		if pair[1] != "" && pair[1] != pair[2] {
			path, e := filepath.Abs(pair[1])
			if e == nil {
				args = append(args, pair[0], path)
			}
		}
	}
	if o.DBExplicit {
		path, e := filepath.Abs(o.DB)
		if e == nil {
			args = append(args, "--db", path)
		}
	}
	return args
}

func configureMCP(ctx context.Context, o options, w io.Writer) error {
	if o.Client == "" && o.MCPCommand == "install" {
		if o.ConfigPath != "" {
			return fmt.Errorf("--config requires --client")
		}
		results := []json.RawMessage{}
		for _, client := range history.Providers() {
			if client == "openclaw" {
				continue
			}
			one := o
			one.Client = client
			path, err := configTarget(one)
			if err != nil {
				continue
			}
			if _, err := os.Stat(path); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return err
			}
			var output bytes.Buffer
			if err := configureMCP(ctx, one, &output); err != nil {
				return fmt.Errorf("%s: %w", client, err)
			}
			results = append(results, bytes.TrimSpace(output.Bytes()))
		}
		if len(results) == 0 {
			return fmt.Errorf("no client configuration detected; use sa mcp install --client CLIENT")
		}
		return writeJSON(w, results)
	}
	if o.Client != "dsh" || o.ConfigPath != "" {
		return configureOneMCP(ctx, o, w)
	}
	if o.Scope != "user" {
		return fmt.Errorf("DSH profile registration uses --scope user or an explicit --config")
	}
	type saved struct {
		path   string
		before []byte
		exists bool
	}
	files := []saved{}
	root := o.roots().Additional["dsh"]
	for _, profile := range []string{"web", "desktop", "headless", "acp"} {
		path := filepath.Join(root, "profiles", profile, "cordis.patch.yml")
		raw, e := os.ReadFile(path)
		exists := e == nil
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if !exists && profile != "web" && profile != "desktop" {
			continue
		}
		files = append(files, saved{path, raw, exists})
	}
	results := []json.RawMessage{}
	// Validate every target before the first write, including dry-run syntax checks.
	for _, file := range files {
		one := o
		one.ConfigPath = file.path
		one.DryRun = true
		var out bytes.Buffer
		if e := configureOneMCP(ctx, one, &out); e != nil {
			return e
		}
		results = append(results, bytes.TrimSpace(out.Bytes()))
	}
	if !o.DryRun {
		results = nil
		for i, file := range files {
			one := o
			one.ConfigPath = file.path
			var out bytes.Buffer
			if e := configureOneMCP(ctx, one, &out); e != nil {
				for _, previous := range files[:i] {
					if previous.exists {
						current, readErr := os.ReadFile(previous.path)
						if readErr == nil {
							if _, restoreErr := replaceConfig(previous.path, current, previous.before, true); restoreErr != nil {
								return fmt.Errorf("%w; rollback %s: %v", e, previous.path, restoreErr)
							}
						}
					} else {
						os.Remove(previous.path)
					}
				}
				return e
			}
			results = append(results, bytes.TrimSpace(out.Bytes()))
		}
	}
	return writeJSON(w, map[string]any{"schema_version": schemaVersion, "client": "dsh", "dry_run": o.DryRun, "profiles": results, "next_step": "Reload DSH profiles to connect the MCP server."})
}

func additionalConfigTarget(o options) (string, error) {
	root := o.roots().Additional[o.Client]
	if o.Scope == "project" {
		return "", fmt.Errorf("%s uses user configuration here; use --scope user or --config for an explicit native file", o.Client)
	}
	switch o.Client {
	case "agy":
		return filepath.Join(root, "config", "mcp_config.json"), nil
	case "codebuddy":
		home, _ := os.UserHomeDir()
		if os.Getenv("CODEBUDDY_CONFIG_DIR") != "" || o.ProviderHomes["codebuddy"] != "" {
			home = root
		}
		paths := []string{filepath.Join(root, ".mcp.json"), filepath.Join(root, "mcp.json"), filepath.Join(home, ".codebuddy.json")}
		for _, p := range paths {
			if _, e := os.Stat(p); e == nil {
				return p, nil
			}
		}
		return paths[0], nil
	case "hermes":
		return filepath.Join(root, "config.yaml"), nil
	case "dsh":
		return filepath.Join(root, "profiles", "web", "cordis.patch.yml"), nil
	case "zcode":
		return filepath.Join(root, "cli", "config.json"), nil
	default:
		return filepath.Join(root, "mcp.json"), nil
	}
}

func yamlField(obj *yaml.Node, key string) *yaml.Node {
	if obj == nil || obj.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(obj.Content); i += 2 {
		if obj.Content[i].Value == key {
			return obj.Content[i+1]
		}
	}
	return nil
}
func yamlSet(obj *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i < len(obj.Content); i += 2 {
		if obj.Content[i].Value == key {
			obj.Content[i+1] = value
			return
		}
	}
	obj.Content = append(obj.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}
func yamlDelete(obj *yaml.Node, key string) {
	for i := 0; i < len(obj.Content); i += 2 {
		if obj.Content[i].Value == key {
			obj.Content = append(obj.Content[:i], obj.Content[i+2:]...)
			return
		}
	}
}
func yamlNode(v any) *yaml.Node    { n := &yaml.Node{}; n.Encode(v); return n }
func yamlObject(n *yaml.Node) bool { return n != nil && n.Kind == yaml.MappingNode }
func cloneYAML(n *yaml.Node) *yaml.Node {
	copy := *n
	copy.Content = make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		copy.Content[i] = cloneYAML(c)
	}
	return &copy
}
func equalYAML(a, b *yaml.Node) bool {
	if a.Kind != b.Kind || a.Tag != b.Tag || a.Value != b.Value || len(a.Content) != len(b.Content) {
		return false
	}
	for i := range a.Content {
		if !equalYAML(a.Content[i], b.Content[i]) {
			return false
		}
	}
	return true
}
func yamlString(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	return n.Value
}

// Edit YAML nodes so comments, native fields and custom tags survive registration.
func editYAMLConfig(before []byte, o options, server map[string]any) ([]byte, bool, error) {
	var doc yaml.Node
	if len(bytes.TrimSpace(before)) == 0 {
		if o.Client == "dsh" {
			before = []byte("[]\n")
		} else {
			before = []byte("{}\n")
		}
	}
	dec := yaml.NewDecoder(bytes.NewReader(before))
	if e := dec.Decode(&doc); e != nil {
		return nil, false, e
	}
	var extra yaml.Node
	if e := dec.Decode(&extra); e != io.EOF {
		return nil, false, fmt.Errorf("expected exactly one YAML document")
	}
	if len(doc.Content) != 1 {
		return nil, false, fmt.Errorf("expected a YAML document")
	}
	root := doc.Content[0]
	original := cloneYAML(&doc)
	if o.Client == "hermes" {
		if root.Kind != yaml.MappingNode {
			return nil, false, fmt.Errorf("Hermes config must be a mapping")
		}
		group := yamlField(root, "mcp_servers")
		if group == nil {
			if o.MCPCommand == "uninstall" {
				return before, false, nil
			}
			group = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			yamlSet(root, "mcp_servers", group)
		}
		if group.Kind != yaml.MappingNode {
			return nil, false, fmt.Errorf("mcp_servers must be a mapping")
		}
		if o.MCPCommand == "uninstall" {
			yamlDelete(group, serverName)
		} else {
			entry := yamlField(group, serverName)
			if entry == nil {
				entry = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				yamlSet(group, serverName, entry)
			}
			if entry.Kind != yaml.MappingNode {
				return nil, false, fmt.Errorf("existing server must be a mapping")
			}
			yamlDelete(entry, "url")
			yamlDelete(entry, "headers")
			yamlDelete(entry, "type")
			for _, k := range []string{"command", "args"} {
				yamlSet(entry, k, yamlNode(server[k]))
			}
			yamlSet(entry, "enabled", yamlNode(true))
		}
	} else {
		if root.Kind != yaml.SequenceNode {
			return nil, false, fmt.Errorf("DSH profile patch must be a sequence")
		}
		var found *yaml.Node
		var parent *yaml.Node
		at := -1
		observe := func(list *yaml.Node) error {
			for i, entry := range list.Content {
				cfg := yamlField(entry, "config")
				if yamlString(yamlField(entry, "id")) == "sa-mcp-"+serverName && (yamlString(yamlField(entry, "name")) != "@deepseek-ai/dsh-mcp-client" || yamlString(yamlField(cfg, "serverName")) != serverName) {
					return fmt.Errorf("DSH plugin ID sa-mcp-%s is already in use", serverName)
				}
				if yamlString(yamlField(entry, "name")) == "@deepseek-ai/dsh-mcp-client" && yamlString(yamlField(cfg, "serverName")) == serverName {
					if found != nil {
						return fmt.Errorf("duplicate DSH MCP entry")
					}
					found, parent, at = entry, list, i
				}
			}
			return nil
		}
		if e := observe(root); e != nil {
			return nil, false, e
		}
		for _, entry := range root.Content {
			if insert := yamlField(entry, "insert"); insert != nil {
				if insert.Kind != yaml.SequenceNode {
					return nil, false, fmt.Errorf("DSH insert must be a sequence")
				}
				if e := observe(insert); e != nil {
					return nil, false, e
				}
			}
		}
		if o.MCPCommand == "uninstall" {
			if found == nil {
				return before, false, nil
			}
			parent.Content = append(parent.Content[:at], parent.Content[at+1:]...)
			if len(parent.Content) == 0 && parent != root {
				for i, entry := range root.Content {
					if len(entry.Content) == 2 && yamlField(entry, "insert") == parent {
						root.Content = append(root.Content[:i], root.Content[i+1:]...)
						break
					}
				}
			}
		} else {
			if found == nil {
				found = yamlNode(map[string]any{"id": "sa-mcp-" + serverName, "name": "@deepseek-ai/dsh-mcp-client", "config": map[string]any{}})
				insert := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{found}}
				patch := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				yamlSet(patch, "insert", insert)
				root.Content = append(root.Content, patch)
			}
			cfg := yamlField(found, "config")
			if !yamlObject(cfg) {
				return nil, false, fmt.Errorf("DSH MCP config must be a mapping")
			}
			for _, k := range []string{"url", "headers", "type"} {
				yamlDelete(cfg, k)
			}
			yamlSet(cfg, "serverName", yamlNode(serverName))
			yamlSet(cfg, "transport", yamlNode("stdio"))
			yamlSet(cfg, "command", yamlNode(server["command"]))
			yamlSet(cfg, "args", yamlNode(server["args"]))
		}
	}
	// Compare semantic values instead of output whitespace for idempotence.
	if equalYAML(original, &doc) {
		return before, false, nil
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if e := enc.Encode(&doc); e != nil {
		return nil, false, e
	}
	enc.Close()
	return out.Bytes(), true, nil
}
