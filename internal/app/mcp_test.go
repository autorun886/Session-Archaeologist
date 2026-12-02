package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"session-archaeologist/internal/cache"
)

func TestMCPWorkflow(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "codex", "sessions", "rollout-"+testCodexUUID+".jsonl")
	if e := os.MkdirAll(filepath.Dir(source), 0755); e != nil {
		t.Fatal(e)
	}
	text := strings.Repeat("原始对话", 5000)
	records := []any{
		map[string]any{"type": "session_meta", "payload": map[string]any{"id": testCodexUUID}},
		map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "id": "u", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": text}}}},
		map[string]any{"type": "response_item", "payload": map[string]any{"type": "message", "id": "a", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "answer"}}}},
	}
	f, e := os.Create(source)
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range records {
		if e = json.NewEncoder(f).Encode(r); e != nil {
			t.Fatal(e)
		}
	}
	f.Close()
	base, e := parse([]string{"mcp", "--source", source, "--codex-home", filepath.Join(dir, "codex"), "--claude-home", filepath.Join(dir, "claude"), "--db", filepath.Join(dir, "absent.db"), "--cache-dir", filepath.Join(dir, "cache")})
	if e != nil {
		t.Fatal(e)
	}
	t.Run("cache off with shared manager", func(t *testing.T) {
		manager, err := cache.New(base.CacheSettings.config())
		if err != nil {
			t.Fatal(err)
		}
		o := base
		o.Command = "conversation"
		o.CacheMode = "off"
		o.MCP = true
		var out bytes.Buffer
		if err := execute(context.Background(), o, &out, manager); err != nil {
			t.Fatal(err)
		}
		status, err := manager.Status()
		if err != nil {
			t.Fatal(err)
		}
		if status.Entries != 0 || status.MemoryBytes != 0 || status.Stats.Misses != 0 {
			t.Fatalf("disabled cache used shared manager: %+v", status)
		}
	})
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
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, e := client.Connect(ctx, ct, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer cs.Close()
	list, e := cs.ListTools(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	if len(list.Tools) != 15 {
		t.Fatalf("tool count %d", len(list.Tools))
	}
	call := func(name string, args any, wantError bool) map[string]any {
		t.Helper()
		r, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if e != nil {
			t.Fatal(e)
		}
		if r.IsError != wantError {
			t.Fatalf("%s: %+v", name, r)
		}
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		var data map[string]any
		if e = json.Unmarshal(b, &data); e != nil {
			t.Fatal(e)
		}
		var textData any
		if e = json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &textData); e != nil {
			t.Fatal(e)
		}
		if !reflect.DeepEqual(textData, data) {
			t.Fatal("text/structured mismatch")
		}
		return data
	}
	call("sa_sessions", map[string]any{}, false)
	directory := call("sa_conversation", map[string]any{"directory": true}, false)
	for _, raw := range directory["items"].([]any) {
		item := raw.(map[string]any)
		if item["role"] != "user" || item["source"] != nil {
			t.Fatalf("noncompact directory: %v", item)
		}
	}
	discovered := call("sa_discover", map[string]any{"provider": "codex", "recent": 1}, false)
	items := discovered["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("discovery: %v", discovered)
	}
	read := items[0].(map[string]any)["read"].(map[string]any)
	call(read["tool"].(string), read["arguments"], false)
	call("sa_result", map[string]any{}, true)
	call("sa_conversation", map[string]any{"limit": -1}, true)
	call("sa_conversation", map[string]any{"bogus": true}, true)
	call("sa_conversation", map[string]any{"sessions": nil}, true)
	data := call("sa_conversation", map[string]any{"budget": 4096}, false)
	continuation, ok := data["continuation"].(map[string]any)
	if !ok {
		t.Fatalf("no continuation: %v", data)
	}
	if _, exists := continuation["command"]; exists {
		t.Fatal("CLI action in MCP")
	}
	call(continuation["tool"].(string), continuation["arguments"], false)
	call("sa_import", map[string]any{}, false)
	call("sa_cache_status", map[string]any{}, false)
	call("sa_cache_prune", map[string]any{}, false)
	call("sa_cache_clear", map[string]any{}, false)
	if _, e := cs.CallTool(ctx, &mcp.CallToolParams{Name: "unknown", Arguments: map[string]any{}}); e == nil {
		t.Fatal("unknown tool accepted")
	}
}
