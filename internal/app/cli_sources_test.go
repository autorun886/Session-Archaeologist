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

const testCodexUUID = "01a21ce6-0190-7353-921d-a18d7234db89"
const testClaudeUUID = "f7cc32fa-57aa-4888-9d36-5f4c92ddecfe"

func TestMixedResumeSelectors(t *testing.T) {
	want := []string{"ses_a", "codex:" + testCodexUUID, "claude:" + testClaudeUUID}
	for _, args := range [][]string{
		{"conversation", "opencode", "-s", "ses_a", "codex", "resume", testCodexUUID, "claude", "--resume", testClaudeUUID},
		{"conversation", "opencode -s ses_a", "codex resume " + testCodexUUID, "claude --resume " + testClaudeUUID},
		{"conversation", "-s", "ses_a,codex:" + testCodexUUID + ",claude:" + testClaudeUUID, "-s", "opencode:ses_a"},
	} {
		o, e := parse(args)
		if e != nil {
			t.Fatal(e)
		}
		if !reflect.DeepEqual(o.Sessions, want) {
			t.Fatalf("mixed selector order/dedup: %v", o.Sessions)
		}
	}
	for _, args := range [][]string{{"sessions", "codex", "resume"}, {"sessions", "claude --resume invalid"}, {"sessions", "-s", "claude:ses_a"}} {
		if _, e := parse(args); e == nil {
			t.Fatalf("invalid selector accepted: %v", args)
		}
	}
}

func TestProfileOfMissingSourceReturnsError(t *testing.T) {
	var out bytes.Buffer
	e := run(context.Background(), []string{"sessions", "-s", "ses_missing", "--db", filepath.Join(t.TempDir(), "missing.db"), "--cache", "off", "--profile"}, &out)
	if e == nil {
		t.Fatal("missing source accepted")
	}
}

func TestImportManifestAndMixedProviderWorkflow(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SA_CACHE_DIR", filepath.Join(dir, "cache"))
	codexRoot := filepath.Join(dir, "codex")
	claudeRoot := filepath.Join(dir, "claude")
	codexFile := filepath.Join(codexRoot, "sessions", "2026", "11", "rollout-"+testCodexUUID+".jsonl")
	claudeFile := filepath.Join(claudeRoot, "projects", "project", testClaudeUUID+".jsonl")
	if e := os.MkdirAll(filepath.Dir(codexFile), 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(filepath.Dir(claudeFile), 0755); e != nil {
		t.Fatal(e)
	}
	codex := `{"type":"session_meta","payload":{"id":"` + testCodexUUID + `","cwd":"D:/codex"}}
{"type":"response_item","payload":{"type":"message","id":"u","role":"user","content":[{"type":"input_text","text":"codex question"}]}}
{"type":"response_item","payload":{"type":"function_call","id":"call-record","call_id":"native-codex","name":"shell","arguments":"{\"command\":\"echo codex\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","id":"result-record","call_id":"native-codex","output":"codex original output"}}
{"type":"response_item","payload":{"type":"message","id":"answer","role":"assistant","content":[{"type":"output_text","text":"codex answer"}]}}
`
	claude := `{"type":"user","uuid":"user","sessionId":"` + testClaudeUUID + `","message":{"content":"claude question"}}
{"type":"assistant","uuid":"assistant","parentUuid":"user","sessionId":"` + testClaudeUUID + `","message":{"content":[{"type":"tool_use","id":"native-claude","name":"Read","input":{"file_path":"D:/file.txt"}}]}}
{"type":"user","uuid":"tool-result","parentUuid":"assistant","sessionId":"` + testClaudeUUID + `","message":{"content":[{"type":"tool_result","tool_use_id":"native-claude","content":"claude original output"}]}}
{"type":"assistant","uuid":"final","parentUuid":"tool-result","sessionId":"` + testClaudeUUID + `","message":{"content":[{"type":"text","text":"claude answer"}]}}
`
	if e := os.WriteFile(codexFile, []byte(codex), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(claudeFile, []byte(claude), 0600); e != nil {
		t.Fatal(e)
	}
	invoke := func(args ...string) map[string]json.RawMessage {
		t.Helper()
		var b bytes.Buffer
		if e := run(context.Background(), args, &b); e != nil {
			t.Fatal(e)
		}
		var m map[string]json.RawMessage
		if e := json.Unmarshal(b.Bytes(), &m); e != nil {
			t.Fatal(e)
		}
		return m
	}
	manifest := filepath.Join(dir, "selected.json")
	invoke("import", "claude --resume "+testClaudeUUID, "codex resume "+testCodexUUID, "--claude-home", claudeRoot, "--codex-home", codexRoot, "--out", manifest)
	value := invoke("sessions", "--manifest", manifest, "--db", filepath.Join(dir, "missing-opencode.db"))
	var summaries []struct {
		ID    string `json:"id"`
		Calls int    `json:"calls"`
	}
	_ = json.Unmarshal(value["items"], &summaries)
	if len(summaries) != 2 || summaries[0].ID != "claude:"+testClaudeUUID || summaries[1].ID != "codex:"+testCodexUUID || summaries[0].Calls != 1 || summaries[1].Calls != 1 {
		t.Fatalf("manifest/order loading failed: %+v", summaries)
	}
	conversation := invoke("conversation", "--manifest", manifest)
	var entries []struct{ ID, SessionID, Role, Text string }
	_ = json.Unmarshal(conversation["items"], &entries)
	if len(entries) != 4 {
		t.Fatal("tool-result user was exposed as a human request")
	}
	hits := invoke("search", "--manifest", manifest, "--in", "output", "--query", "original output")
	if string(hits["total"]) != "2" {
		t.Fatal("cross-provider search missed evidence")
	}
	var matches []hit
	_ = json.Unmarshal(hits["items"], &matches)
	for _, h := range matches {
		read := invoke(h.Matches[0].Read.Args...)
		var text string
		_ = json.Unmarshal(read["text"], &text)
		if text != "claude original output" && text != "codex original output" {
			t.Fatal("generated source-map read did not resolve original evidence")
		}
		window := invoke(h.Context.Args...)
		if len(window["items"]) == 0 {
			t.Fatal("native context missing")
		}
	}
	native := invoke("result", "--source", codexFile, "--call", "native-codex", "--view", "input")
	var source struct {
		Pointer string `json:"json_pointer"`
	}
	_ = json.Unmarshal(native["source"], &source)
	if source.Pointer != "/payload/arguments" {
		t.Fatal("native input used an OpenCode pointer")
	}
	fromFiles := invoke("sessions", "--source", claudeFile, "--source", codexFile)
	if string(fromFiles["total"]) != "2" {
		t.Fatal("multi-file input failed")
	}
	copyPath := filepath.Join(dir, "copied-codex.jsonl")
	if e := os.WriteFile(copyPath, []byte(codex), 0600); e != nil {
		t.Fatal(e)
	}
	overridden := invoke("sessions", "--manifest", manifest, "--source-map", "codex:"+testCodexUUID+"="+copyPath)
	var sources []struct {
		Provider string `json:"provider"`
		File     string `json:"source_file"`
	}
	_ = json.Unmarshal(overridden["items"], &sources)
	if len(sources) != 2 || sources[1].File != copyPath {
		t.Fatal("explicit source override lost to manifest")
	}
	var b bytes.Buffer
	if e := run(context.Background(), []string{"import", "--source", codexFile, "--out", codexFile}, &b); e == nil {
		t.Fatal("manifest output overwrote source history")
	}
	if body, _ := os.ReadFile(codexFile); string(body) != codex {
		t.Fatal("import modified original log")
	}
}
