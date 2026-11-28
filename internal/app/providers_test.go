package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExtendedResumeSelectorsAndHomeOverrides(t *testing.T) {
	args := []string{"conversation", "gemini --resume gemini-one", "copilot", "--resume", "copilot-one", "grok --resume grok-one", "cursor-agent --resume cursor-one", "--gemini-home", "g-home", "--copilot-home", "c-home", "--grok-home", "x-home", "--cursor-home", "u-home"}
	o, e := parse(args)
	if e != nil {
		t.Fatal(e)
	}
	want := []string{"gemini:gemini-one", "copilot:copilot-one", "grok:grok-one", "cursor:cursor-one"}
	if !reflect.DeepEqual(o.Sessions, want) {
		t.Fatal(o.Sessions)
	}
	if o.GeminiHome != "g-home" || o.CopilotHome != "c-home" || o.GrokHome != "x-home" || o.CursorHome != "u-home" {
		t.Fatal("lost roots")
	}
	a := action(o, "")
	next, e := parse(a.Args)
	if e != nil || next.GeminiHome != o.GeminiHome || next.CursorHome != o.CursorHome {
		t.Fatal(next, e)
	}
	for _, provider := range []string{"gemini", "copilot", "grok", "cursor"} {
		if _, _, e := sourceMapArgument(provider + ":test=path"); e != nil {
			t.Fatal(e)
		}
	}
}

func TestNewProviderCLIManifestSearchAndContinuation(t *testing.T) {
	dir := t.TempDir()
	copilot := filepath.Join(dir, "copilot", "session-state", "cli-one", "events.jsonl")
	gemini := filepath.Join(dir, "gemini", "tmp", "project", "chats", "session-cli-two.json")
	os.MkdirAll(filepath.Dir(copilot), 0755)
	os.MkdirAll(filepath.Dir(gemini), 0755)
	content := `{"id":"meta","type":"session.start","data":{"sessionId":"cli-one","context":{"cwd":"D:/project"}}}
{"id":"u","type":"user.message","data":{"content":"question"}}
{"id":"c","type":"tool.execution_start","data":{"toolCallId":"t","toolName":"bash","arguments":{"command":"echo evidence"}}}
{"id":"r","type":"tool.execution_complete","data":{"toolCallId":"t","success":true,"result":{"content":"evidence"}}}
{"id":"a","type":"assistant.message","data":{"content":"answer"}}
`
	os.WriteFile(copilot, []byte(content), 0600)
	g := map[string]any{"sessionId": "cli-two", "messages": []any{map[string]any{"id": "g-user", "type": "user", "content": "gemini question"}, map[string]any{"id": "g-answer", "type": "gemini", "content": "gemini answer"}}}
	raw, _ := json.Marshal(g)
	os.WriteFile(gemini, raw, 0600)
	manifest := filepath.Join(dir, "selection.json")
	invokeJSON(t, "import", "--source", copilot, "--source", gemini, "--out", manifest)
	v := invokeJSON(t, "conversation", "--manifest", manifest, "--cache-dir", filepath.Join(dir, "cache"))
	if len(v["items"].([]any)) != 4 {
		t.Fatal(v)
	}
	matched := invokeJSON(t, "search", "--manifest", manifest, "--in", "output", "--query", "evidence", "--cache", "off")
	if matched["total"] != float64(1) {
		t.Fatal(matched)
	}
	calls := invokeJSON(t, "calls", "--manifest", manifest, "--all", "--cache", "off")
	id := calls["items"].([]any)[0].(map[string]any)["id"].(string)
	result := invokeJSON(t, "result", "--manifest", manifest, "--call", id, "--view", "output", "--cache", "off")
	if result["text"] != "evidence" {
		t.Fatal(result)
	}
	var out bytes.Buffer
	if e := run(context.Background(), []string{"sessions", "--provider", "gemini", "--gemini-home", filepath.Join(dir, "gemini"), "--budget", "0"}, &out); e != nil {
		t.Fatal(e)
	}
	var found map[string]any
	json.Unmarshal(out.Bytes(), &found)
	if len(found["items"].([]any)) != 1 {
		t.Fatal(found)
	}
}

func TestGeminiHomeEnvironmentMatchesUpstream(t *testing.T) {
	t.Setenv("GEMINI_CLI_HOME", t.TempDir())
	if sourceDefaults().GeminiHome != filepath.Join(os.Getenv("GEMINI_CLI_HOME"), ".gemini") {
		t.Fatal("GEMINI_CLI_HOME must replace parent home, not .gemini itself")
	}
}

func TestCopilotToolFilterPreservedAndProjectScopeExplicit(t *testing.T) {
	o := options{Client: "copilot", MCPCommand: "install"}
	before := []byte(`{"mcpServers":{"session-archaeologist":{"command":"old","args":["mcp"],"tools":["sa_search"]}}}`)
	after, _, e := editJSONConfig(before, o, map[string]any{"command": "new", "args": []string{"mcp"}})
	if e != nil {
		t.Fatal(e)
	}
	var doc map[string]any
	json.Unmarshal(after, &doc)
	entry := doc["mcpServers"].(map[string]any)[serverName].(map[string]any)
	if entry["tools"].([]any)[0] != "sa_search" || entry["type"] != "local" {
		t.Fatal(entry)
	}
	o.Scope = "project"
	if _, e = configTarget(o); e == nil {
		t.Fatal("invented implicit Copilot project config")
	}
}
