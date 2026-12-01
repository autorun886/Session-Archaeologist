package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/tailscale/hujson"
	"gopkg.in/yaml.v3"
	"session-archaeologist/internal/history"
)

func invokeJSON(t *testing.T, args ...string) map[string]any {
	t.Helper()
	if len(args) > 1 && args[0] == "mcp" {
		args = append(args, "--json")
	}
	var out bytes.Buffer
	if e := run(context.Background(), args, &out); e != nil {
		t.Fatal(e)
	}
	var v map[string]any
	if e := json.Unmarshal(out.Bytes(), &v); e != nil {
		t.Fatal(e)
	}
	return v
}

func TestVersionIndependentOfSchema(t *testing.T) {
	for _, flag := range []string{"--version", "-v"} {
		v := invokeJSON(t, flag)
		if v["version"] != Version || v["schema_version"] != schemaVersion {
			t.Fatalf("unexpected version: %v", v)
		}
	}
}

func TestMCPConfigLifecycle(t *testing.T) {
	for _, client := range history.Providers() {
		if client == "openclaw" {
			continue
		}
		t.Run(client, func(t *testing.T) {
			dir := t.TempDir()
			config := filepath.Join(dir, "config")
			original := []byte("// keep my comment\n{\"theme\":\"dark\", \"other\": {\"enabled\": true},}\n")
			if client == "codex" || client == "grok" {
				original = []byte("# keep my comment\nmodel = \"custom\"\n\n[mcp_servers.other]\ncommand = \"other-tool\"\n")
			}
			if client == "hermes" {
				original = []byte("# keep my comment\nmodel: custom\nmcp_servers:\n  other:\n    command: other-tool\n")
			}
			if client == "dsh" {
				original = []byte("# keep my comment\n- insert:\n    - id: other\n      name: '@deepseek-ai/dsh-mcp-client'\n      config:\n        serverName: other\n        command: other-tool\n")
			}
			if e := os.WriteFile(config, original, 0600); e != nil {
				t.Fatal(e)
			}
			call := func(op string, extra ...string) map[string]any {
				return invokeJSON(t, append([]string{"mcp", op, "--client", client, "--config", config}, extra...)...)
			}
			preview := call("install", "--dry-run")
			if preview["changed"] != true {
				t.Fatal(preview)
			}
			after, _ := os.ReadFile(config)
			if !bytes.Equal(original, after) {
				t.Fatal("preview changed config")
			}
			backups, _ := filepath.Glob(config + ".sa-backup-*")
			if len(backups) != 0 {
				t.Fatal("preview created backup")
			}
			installed := call("install")
			backup := installed["backup"].(string)
			saved, e := os.ReadFile(backup)
			if e != nil || !bytes.Equal(saved, original) {
				t.Fatal("backup does not match original", e)
			}
			after, _ = os.ReadFile(config)
			if !bytes.Contains(after, []byte("keep my comment")) {
				t.Fatal("lost unrelated comment")
			}
			if found, e := hasMCPRegistration(client, after); e != nil || !found {
				t.Fatalf("registration missing: %v", e)
			}
			unchanged := call("install")
			if unchanged["changed"] != false {
				t.Fatalf("install not idempotent: %v", unchanged)
			}
			removed := call("uninstall")
			if removed["changed"] != true {
				t.Fatal(removed)
			}
			after, _ = os.ReadFile(config)
			if found, e := hasMCPRegistration(client, after); e != nil || found {
				t.Fatalf("registration remained: %v", e)
			}
			if client == "codex" || client == "grok" {
				var v map[string]any
				if e := toml.Unmarshal(after, &v); e != nil {
					t.Fatal(e)
				}
				if v["model"] != "custom" {
					t.Fatal("lost model")
				}
				if _, ok := v["mcp_servers"].(map[string]any)["other"]; !ok {
					t.Fatal("lost other server")
				}
			} else if client == "hermes" || client == "dsh" {
				var doc yaml.Node
				if e := yaml.Unmarshal(after, &doc); e != nil {
					t.Fatal(e)
				}
				if !bytes.Contains(after, []byte("other-tool")) {
					t.Fatal("lost other MCP server")
				}
			} else {
				v, e := hujson.Parse(after)
				if e != nil {
					t.Fatal(e)
				}
				if v.Find("/theme") == nil || v.Find("/other/enabled") == nil {
					t.Fatal("lost existing fields")
				}
			}
			if call("uninstall")["changed"] != false {
				t.Fatal("uninstall not idempotent")
			}
		})
	}
}

func TestConfigRejectsInvalidInputWithoutWriting(t *testing.T) {
	for _, client := range []string{"codex", "claude", "opencode", "cursor", "copilot", "gemini", "grok"} {
		t.Run(client, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "invalid-config")
			data := []byte("{this is not valid")
			os.WriteFile(path, data, 0600)
			var out bytes.Buffer
			if e := run(context.Background(), []string{"mcp", "install", "--client", client, "--config", path}, &out); e == nil {
				t.Fatal("malformed config accepted")
			}
			current, _ := os.ReadFile(path)
			if !bytes.Equal(current, data) {
				t.Fatal("malformed config changed")
			}
		})
	}
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	invokeJSON(t, "mcp", "install", "--client", "claude", "--config", path, "--dry-run")
	if _, e := os.Stat(filepath.Dir(path)); !os.IsNotExist(e) {
		t.Fatal("preview created directory")
	}
}

func TestCodexTableEditingPreservesMultilineTextAndExtraOptions(t *testing.T) {
	original := []byte("prompt = '''\n[mcp_servers.session-archaeologist]\nthis is inside a string\n'''\n[mcp_servers.session-archaeologist]\ncommand='old'\nargs=['mcp']\nstartup_timeout_sec=40\n[mcp_servers.session-archaeologist.env]\nKEEP='value'\n[other]\nx=1\n")
	after, changed, e := editCodexConfig(original, map[string]any{"command": "new", "args": []string{"mcp"}}, false)
	if e != nil || !changed {
		t.Fatal(e)
	}
	var v map[string]any
	if e = toml.Unmarshal(after, &v); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(v["prompt"].(string), "this is inside a string") {
		t.Fatal("multiline text damaged")
	}
	server := v["mcp_servers"].(map[string]any)[serverName].(map[string]any)
	if server["startup_timeout_sec"] != int64(40) || server["env"].(map[string]any)["KEEP"] != "value" {
		t.Fatalf("lost existing options: %v", server)
	}
}

func TestOpenCodeConfigFormats(t *testing.T) {
	for _, format := range []string{"v1", "v2"} {
		o := options{Client: "opencode", MCPCommand: "install", OpenCodeFormat: format}
		after, _, e := editJSONConfig([]byte("{}"), o, map[string]any{"command": "binary"})
		if e != nil {
			t.Fatal(e)
		}
		v, _ := hujson.Parse(after)
		ptr := "/mcp/" + serverName
		if format == "v2" {
			ptr = "/mcp/servers/" + serverName
		}
		if v.Find(ptr+"/command") == nil {
			t.Fatalf("wrong format %s: %s", format, after)
		}
		o.OpenCodeFormat = "auto"
		_, changed, e := editJSONConfig(after, o, map[string]any{"command": "binary"})
		if e != nil || changed {
			t.Fatalf("auto format changed %s: %v", format, e)
		}
	}
}

func TestOpenCodeTimeoutOptionsAreNotLegacyServers(t *testing.T) {
	o := options{Client: "opencode", MCPCommand: "install", OpenCodeFormat: "auto"}
	after, _, e := editJSONConfig([]byte(`{"mcp":{"timeout":{"startup":45000}}}`), o, map[string]any{"command": "binary"})
	if e != nil {
		t.Fatal(e)
	}
	v, _ := hujson.Parse(after)
	if v.Find("/mcp/servers/"+serverName) == nil || v.Find("/mcp/timeout/startup") == nil {
		t.Fatal("incorrect format detection")
	}
}

func TestConfigConflictDoesNotOverwrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	os.WriteFile(path, []byte("changed"), 0600)
	if _, e := replaceConfig(path, []byte("before"), []byte("after"), true); e == nil {
		t.Fatal("overwrote concurrent edit")
	}
	current, _ := os.ReadFile(path)
	if string(current) != "changed" {
		t.Fatal("source changed")
	}
}

func TestProjectScopeTargets(t *testing.T) {
	project := t.TempDir()
	for client, suffix := range map[string]string{"codex": filepath.Join(".codex", "config.toml"), "claude": ".mcp.json", "opencode": "opencode.jsonc"} {
		o, _ := parse([]string{"mcp", "install", "--client", client, "--scope", "project", "--project", project})
		path, e := configTarget(o)
		if e != nil || path != filepath.Join(project, suffix) {
			t.Fatalf("%s: %s %v", client, path, e)
		}
	}
}

func TestDoctorMissingAndMalformedConfig(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "client.json")
	os.WriteFile(config, []byte("not JSON"), 0600)
	v := invokeJSON(t, "doctor", "--client", "claude", "--config", config, "--db", filepath.Join(dir, "absent.db"), "--codex-home", filepath.Join(dir, "codex"), "--claude-home", filepath.Join(dir, "claude"), "--cache-dir", filepath.Join(dir, "cache"))
	if v["ok"] != false {
		t.Fatal("broken environment marked healthy")
	}
	found := false
	for _, raw := range v["checks"].([]any) {
		c := raw.(map[string]any)
		if c["check"] == "claude_mcp" && c["status"] == "error" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing syntax diagnostic")
	}
}
