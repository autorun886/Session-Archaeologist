package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAdditionalProviderHomesCLIAndMCP(t *testing.T) {
	root := t.TempDir()
	pi := filepath.Join(root, "Pi sessions")
	kimi := filepath.Join(root, "Kimi")
	override := filepath.Join(root, "override")
	o, e := parse([]string{"discover", "--provider", "pi", "--provider-home", "pi=" + pi, "--provider-home", "kimi=" + kimi})
	if e != nil {
		t.Fatal(e)
	}
	args := cliArguments(o)
	next, e := parse(args)
	if e != nil || !reflect.DeepEqual(next.ProviderHomes, o.ProviderHomes) {
		t.Fatal(next, e)
	}
	raw, _ := json.Marshal(map[string]any{"provider_home": []string{"pi=" + override}, "provider": "pi"})
	mcpArgs, e := mcpCallArgs(o, "discover", raw)
	if e != nil {
		t.Fatal(e)
	}
	next, e = parse(mcpArgs)
	if e != nil || next.roots().Additional["pi"] != override || next.roots().Additional["kimi"] != kimi {
		t.Fatal(next, e)
	}
}

func TestAdditionalMCPMixedProviderWorkflow(t *testing.T) {
	root := t.TempDir()
	paths := map[string]string{"pi": "pi/sessions/project/fixture.jsonl", "kimi": "kimi/sessions/project/fixture/agents/main/wire.jsonl", "codebuddy": "codebuddy/projects/project/fixture.jsonl"}
	logs := map[string]string{
		"pi": `{"type":"session","id":"fixture","cwd":"D:/fixture"}
{"type":"message","id":"u","message":{"role":"user","content":"inspect"}}
{"type":"message","id":"c","message":{"role":"assistant","content":[{"type":"toolCall","id":"t","name":"bash","arguments":{"command":"echo evidence"}}]}}
{"type":"message","id":"r","message":{"role":"toolResult","toolCallId":"t","content":"original evidence"}}
{"type":"message","id":"a","message":{"role":"assistant","content":"done"}}
`,
		"kimi": `{"type":"context.append_message","message":{"role":"user","content":[{"type":"text","text":"inspect"}]}}
{"type":"context.append_message","message":{"role":"assistant","toolCalls":[{"id":"t","name":"bash","arguments":{"command":"echo evidence"}}]}}
{"type":"context.append_message","message":{"role":"tool","toolCallId":"t","content":"original evidence"}}
{"type":"context.append_message","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}
`,
		"codebuddy": `{"type":"session-meta","sessionId":"fixture"}
{"type":"message","id":"u","role":"user","content":[{"type":"input_text","text":"inspect"}]}
{"type":"function_call","id":"c","callId":"t","name":"bash","arguments":{"command":"echo evidence"}}
{"type":"function_call_result","id":"r","callId":"t","output":"original evidence"}
{"type":"message","id":"a","role":"assistant","content":[{"type":"output_text","text":"done"}]}
`,
	}
	homes := []string{}
	selectors := []string{}
	for _, p := range []string{"pi", "kimi", "codebuddy"} {
		path := filepath.Join(root, filepath.FromSlash(paths[p]))
		os.MkdirAll(filepath.Dir(path), 0755)
		os.WriteFile(path, []byte(logs[p]), 0600)
		homes = append(homes, p+"="+filepath.Join(root, p))
		selectors = append(selectors, p+":fixture")
	}
	base, e := parse([]string{"mcp", "--cache-dir", filepath.Join(root, "cache")})
	if e != nil {
		t.Fatal(e)
	}
	server, e := newMCPServer(base)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	ss, e := server.Connect(ctx, st, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "additional-test", Version: "1"}, nil)
	cs, e := client.Connect(ctx, ct, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer cs.Close()
	call := func(name string, args any) map[string]any {
		t.Helper()
		r, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil || r.IsError {
			t.Fatalf("%s: %+v %v", name, r, e)
		}
		raw, _ := json.Marshal(r.StructuredContent)
		var v map[string]any
		if e = json.Unmarshal(raw, &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	discovered := call("sa_discover", map[string]any{"provider": "pi", "provider_home": homes})
	items := discovered["items"].([]any)
	if len(items) != 1 {
		t.Fatal(discovered)
	}
	read := items[0].(map[string]any)["read"].(map[string]any)
	conversation := call(read["tool"].(string), read["arguments"])
	if len(conversation["items"].([]any)) != 2 {
		t.Fatal(conversation)
	}
	selected := map[string]any{"sessions": selectors, "provider_home": homes}
	imported := call("sa_import", selected)
	if len(imported["sessions"].([]any)) != 3 {
		t.Fatal(imported)
	}
	conversation = call("sa_conversation", selected)
	if len(conversation["items"].([]any)) != 6 {
		t.Fatal(conversation)
	}
	calls := call("sa_calls", map[string]any{"sessions": selectors, "provider_home": homes, "all": true})
	if len(calls["items"].([]any)) != 3 {
		t.Fatal(calls)
	}
	result := call("sa_result", map[string]any{"sessions": []string{"pi:fixture"}, "provider_home": homes, "call": "t", "view": "output"})
	if result["text"] != "original evidence" {
		t.Fatal(result)
	}
	search := call("sa_search", map[string]any{"sessions": selectors, "provider_home": homes, "in": "output", "query": "original evidence"})
	if search["total"] != float64(3) {
		t.Fatal(search)
	}
	// An explicit dialect also imports a renamed export whose filename has no provider clue.
	export := filepath.Join(root, "renamed.jsonl")
	os.WriteFile(export, []byte(logs["pi"]), 0600)
	manifest := filepath.Join(root, "selection.json")
	invokeJSON(t, "import", "--source", "pi="+export, "--out", manifest)
	v := invokeJSON(t, "conversation", "--manifest", manifest, "--cache", "off")
	if len(v["items"].([]any)) != 2 {
		t.Fatal(v)
	}
}
func TestOmpDenylistAndNativeOptionsSurvive(t *testing.T) {
	before := []byte(`{"disabledServers":["other","session-archaeologist"],"enabledServers":["session-archaeologist"],"mcpServers":{"session-archaeologist":{"command":"old","args":["mcp"],"timeout":123,"enabled":false}}}`)
	out, changed, e := editJSONConfig(before, options{Client: "omp", MCPCommand: "install"}, map[string]any{"command": "new", "args": []string{"mcp"}})
	if e != nil || !changed {
		t.Fatal(e)
	}
	var v struct {
		DisabledServers, EnabledServers []string
		MCPServers                      map[string]map[string]any
	}
	if e = json.Unmarshal(out, &v); e != nil {
		t.Fatal(e)
	}
	entry := v.MCPServers[serverName]
	if entry["timeout"] != float64(123) || entry["enabled"] != true || len(v.DisabledServers) != 1 || v.DisabledServers[0] != "other" || len(v.EnabledServers) != 0 {
		t.Fatalf("lost native state: %s", out)
	}
}
func TestDshProfilesPreflightAndLifecycle(t *testing.T) {
	root := t.TempDir()
	args := []string{"--client", "dsh", "--provider-home", "dsh=" + root}
	desktop := filepath.Join(root, "profiles", "desktop", "cordis.patch.yml")
	os.MkdirAll(filepath.Dir(desktop), 0755)
	os.WriteFile(desktop, []byte("invalid: mapping\n"), 0600)
	var out bytes.Buffer
	if e := run(context.Background(), append([]string{"mcp", "install"}, args...), &out); e == nil {
		t.Fatal("invalid second profile accepted")
	}
	web := filepath.Join(root, "profiles", "web", "cordis.patch.yml")
	if _, e := os.Stat(web); !os.IsNotExist(e) {
		t.Fatal("wrote first profile before preflight completed")
	}
	os.WriteFile(desktop, []byte("# keep profile\n[]\n"), 0600)
	acp := filepath.Join(root, "profiles", "acp", "cordis.patch.yml")
	os.MkdirAll(filepath.Dir(acp), 0755)
	os.WriteFile(acp, []byte("[]\n"), 0600)
	for _, op := range []string{"install", "install", "uninstall", "uninstall"} {
		v := invokeJSON(t, append([]string{"mcp", op}, args...)...)
		if len(v["profiles"].([]any)) != 3 {
			t.Fatal(v)
		}
		for _, path := range []string{web, desktop, acp} {
			data, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			present, e := hasMCPRegistration("dsh", data)
			if e != nil || present != (op == "install") {
				t.Fatal(path, present, e)
			}
		}
	}
}
