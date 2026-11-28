package history

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"session-archaeologist/internal/cache"
)

func nativeFixture(t *testing.T, provider string) (SessionRef, Roots, string) {
	t.Helper()
	dir := t.TempDir()
	roots := Roots{Copilot: filepath.Join(dir, "copilot"), Gemini: filepath.Join(dir, "gemini"), Grok: filepath.Join(dir, "grok"), Cursor: filepath.Join(dir, "cursor")}
	output := "ORIGINAL_NATIVE_OUTPUT_" + strings.Repeat("原始结果🙂", 3500)
	write := func(path string, records ...any) {
		t.Helper()
		os.MkdirAll(filepath.Dir(path), 0755)
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		for _, record := range records {
			if e = json.NewEncoder(f).Encode(record); e != nil {
				t.Fatal(e)
			}
		}
	}
	switch provider {
	case "copilot":
		path := filepath.Join(roots.Copilot, "session-state", "copilot-one", "events.jsonl")
		write(path,
			map[string]any{"id": "meta", "type": "session.start", "data": map[string]any{"sessionId": "copilot-one", "context": map[string]any{"cwd": "D:/project"}}},
			map[string]any{"id": "user", "type": "user.message", "data": map[string]any{"content": "inspect the project"}},
			map[string]any{"id": "request", "type": "assistant.message", "data": map[string]any{"toolRequests": []any{map[string]any{"toolCallId": "native-call", "name": "bash", "arguments": map[string]any{"command": "echo fixture"}}}}},
			map[string]any{"id": "start", "type": "tool.execution_start", "data": map[string]any{"toolCallId": "native-call", "toolName": "bash", "arguments": map[string]any{"command": "echo fixture"}}},
			map[string]any{"id": "result", "type": "tool.execution_complete", "data": map[string]any{"toolCallId": "native-call", "success": true, "result": map[string]any{"content": "short", "detailedContent": output}}},
			map[string]any{"id": "answer", "type": "assistant.message", "data": map[string]any{"content": "verified"}},
			map[string]any{"id": "child", "agentId": "child-agent", "type": "user.message", "data": map[string]any{"content": "not a top-level user prompt"}},
		)
		return SessionRef{provider, "copilot-one", path}, roots, output
	case "gemini":
		path := filepath.Join(roots.Gemini, "tmp", "project", "chats", "session-2026-gemini-one.json")
		write(path, map[string]any{"sessionId": "gemini-one", "directories": []string{"D:/project"}, "messages": []any{
			map[string]any{"id": "user", "type": "user", "content": []any{map[string]any{"text": "inspect the project"}}},
			map[string]any{"id": "request", "type": "gemini", "content": "", "toolCalls": []any{map[string]any{"id": "native-call", "name": "read_file", "args": map[string]any{"file_path": "D:/file.txt"}, "status": "success", "result": []any{map[string]any{"functionResponse": map[string]any{"response": map[string]any{"output": output}}}}}}},
			map[string]any{"id": "answer", "type": "gemini", "content": []any{map[string]any{"text": "verified"}}},
		}})
		return SessionRef{provider, "gemini-one", path}, roots, output
	case "grok":
		folder := filepath.Join(roots.Grok, "sessions", "project", "grok-one")
		write(filepath.Join(folder, "summary.json"), map[string]any{"info": map[string]any{"id": "grok-one", "cwd": "D:/project"}, "generated_title": "Grok fixture"})
		path := filepath.Join(folder, "updates.jsonl")
		update := func(fields any) any {
			return map[string]any{"timestamp": 1700000000, "method": "session/update", "params": map[string]any{"sessionId": "grok-one", "update": fields}}
		}
		write(path,
			update(map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]any{"type": "text", "text": "inspect the project"}}),
			update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "native-call", "title": "read_file", "status": "in_progress", "rawInput": map[string]any{"path": "D:/file.txt"}}),
			update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "native-call", "status": "completed", "rawOutput": map[string]any{"output": output}}),
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "veri"}}),
			update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "fied"}}),
		)
		return SessionRef{provider, "grok-one", path}, roots, output
	case "cursor":
		path := filepath.Join(roots.Cursor, "globalStorage", "state.vscdb")
		os.MkdirAll(filepath.Dir(path), 0755)
		db, e := sql.Open("sqlite", path)
		if e != nil {
			t.Fatal(e)
		}
		defer db.Close()
		db.Exec(`CREATE TABLE cursorDiskKV(key TEXT PRIMARY KEY,value TEXT)`)
		put := func(key string, v any) {
			data, _ := json.Marshal(v)
			if _, e := db.Exec(`INSERT INTO cursorDiskKV VALUES(?,?)`, key, string(data)); e != nil {
				t.Fatal(e)
			}
		}
		put("composerData:cursor-one", map[string]any{"composerId": "cursor-one", "name": "Cursor fixture", "createdAt": 1700000000000, "fullConversationHeadersOnly": []any{map[string]any{"bubbleId": "user"}, map[string]any{"bubbleId": "request"}, map[string]any{"bubbleId": "answer"}, map[string]any{"bubbleId": "absent"}}})
		put("bubbleId:cursor-one:user", map[string]any{"bubbleId": "user", "type": 1, "text": "inspect the project", "workspaceProjectDir": "D:/project"})
		resultJSON, _ := json.Marshal(map[string]any{"content": output})
		put("bubbleId:cursor-one:request", map[string]any{"bubbleId": "request", "type": 2, "toolFormerData": map[string]any{"toolCallId": "native-call", "name": "read_file", "rawArgs": `{"target_file":"D:/file.txt"}`, "status": "completed", "result": string(resultJSON)}})
		put("bubbleId:cursor-one:answer", map[string]any{"bubbleId": "answer", "type": 2, "text": "verified"})
		return SessionRef{provider, "cursor-one", path}, roots, output
	}
	t.Fatal(provider)
	return SessionRef{}, roots, ""
}

func TestNativeProvidersProgressiveEvidenceAndCache(t *testing.T) {
	for _, provider := range []string{"copilot", "gemini", "grok", "cursor"} {
		t.Run(provider, func(t *testing.T) {
			ref, roots, output := nativeFixture(t, provider)
			manager, e := cache.New(cache.Config{Dir: filepath.Join(t.TempDir(), "cache"), DiskBytes: 16 << 20, MemoryBytes: 4 << 20, EntryBytes: 4 << 20, MaxEntries: 32, TTL: time.Hour})
			if e != nil {
				t.Fatal(e)
			}
			items, warnings, e := Discover(context.Background(), roots, DiscoveryOptions{Provider: provider})
			if e != nil || len(items) != 1 || len(warnings) != 0 {
				t.Fatal(items, warnings, e)
			}
			roots.Files = map[string]string{Qualified(provider, ref.ID): ref.File}
			resolved, e := ResolveSources([]string{Qualified(provider, ref.ID)}, roots)
			if e != nil || len(resolved) != 1 {
				t.Fatal(resolved, e)
			}
			r, e := openNative(context.Background(), ref, manager)
			if e != nil {
				t.Fatal(e)
			}
			ss, e := r.Catalogue()
			if e != nil {
				t.Fatal(e)
			}
			s := ss[0]
			if len(s.Conversation) != 2 || len(s.Calls) != 1 {
				t.Fatalf("conversation=%d calls=%d", len(s.Conversation), len(s.Calls))
			}
			if s.Conversation[0].Role != "user" || s.Conversation[1].Text != "verified" {
				t.Fatal(s.Conversation)
			}
			call := s.Calls[0]
			if call.ReplyID != s.Conversation[1].ID || call.UserID != s.Conversation[0].ID {
				t.Fatalf("bad attribution: %+v", call)
			}
			if e = r.HydrateCall(&call, false); e != nil {
				t.Fatal(e)
			}
			if call.OutputText() != output {
				t.Fatalf("output mismatch: %.80s", call.OutputText())
			}
			if !json.Valid(call.RawPart()) || string(call.Input) == "null" {
				t.Fatal("missing original evidence")
			}
			var original map[string]json.RawMessage
			json.Unmarshal(call.RawPart(), &original)
			if original["call"] == nil || original["results"] == nil {
				t.Fatal("missing linked original records")
			}
			if provider == "cursor" && call.Source.RecordKey == "" {
				t.Fatal("missing SQLite key")
			}
			if provider == "gemini" && call.Source.RecordPointer != "/messages/1" {
				t.Fatal("missing document locator")
			}
			r.Close()
			warm, e := openNative(context.Background(), ref, manager)
			if e != nil {
				t.Fatal(e)
			}
			defer warm.Close()
			if warm.Metrics().CacheBytes == 0 {
				t.Fatal("catalogue cache missed")
			}
			key := cache.Key("native-v1:"+provider+":"+ref.File, ref.ID)
			stamp, _ := sourceStamp(ref.File)
			encoded, ok := manager.Get(key, stamp+":native-1")
			if !ok {
				t.Fatal("no cache entry")
			}
			if bytes.Contains(encoded, []byte("ORIGINAL_NATIVE_OUTPUT_")) {
				t.Fatal("cached original output body")
			}
		})
	}
}

func TestGeminiJSONLJournalPatchAndRewind(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session-journal.jsonl")
	data := `{"sessionId":"journal"}
{"id":"u","type":"user","content":"question"}
{"id":"c","type":"gemini","content":"","toolCalls":[{"id":"t","name":"read_file","args":{"path":"file"},"status":"executing"}]}
{"$patch":{"id":"c","toolCalls":[{"id":"t","result":[{"text":"patched output"}]}]}}
{"id":"a","type":"gemini","content":"answer"}
{"$rewindTo":"c"}
`
	os.WriteFile(path, []byte(data), 0600)
	r, e := openNative(context.Background(), SessionRef{"gemini", "journal", path}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	ss, _ := r.Catalogue()
	call := ss[0].Calls[0]
	if e = r.HydrateCall(&call, false); e != nil {
		t.Fatal(e)
	}
	if call.OutputText() != "patched output" {
		t.Fatal(call.OutputText())
	}
	found := false
	for _, v := range ss[0].Coverage.Items {
		if v.Kind == "rewind" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing journal boundary warning")
	}
}

func TestCursorReadOnlyPinnedSnapshot(t *testing.T) {
	ref, _, output := nativeFixture(t, "cursor")
	db, e := sql.Open("sqlite", ref.File)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.Exec(`PRAGMA journal_mode=WAL`)
	r, e := openNative(context.Background(), ref, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	updated, _ := json.Marshal(map[string]any{"bubbleId": "request", "type": 2, "toolFormerData": map[string]any{"toolCallId": "native-call", "name": "read_file", "rawArgs": "{}", "status": "completed", "result": map[string]any{"content": "changed"}}})
	if _, e = db.Exec(`UPDATE cursorDiskKV SET value=? WHERE key='bubbleId:cursor-one:request'`, string(updated)); e != nil {
		t.Fatal(e)
	}
	ss, _ := r.Catalogue()
	call := ss[0].Calls[0]
	if e = r.HydrateCall(&call, false); e != nil {
		t.Fatal(e)
	}
	if call.OutputText() != output {
		t.Fatal("read escaped SQLite snapshot")
	}
}

func TestCursorTextTranscriptColdAndCachedReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-transcripts", "text-session.txt")
	os.MkdirAll(filepath.Dir(path), 0755)
	answer := strings.Repeat("原文 ", 1000) + "\n"
	os.WriteFile(path, []byte("user:\nquestion\nassistant:\n"+answer), 0600)
	manager, e := cache.New(cache.Config{Dir: filepath.Join(t.TempDir(), "cache"), DiskBytes: 8 << 20, MemoryBytes: 2 << 20, EntryBytes: 2 << 20, MaxEntries: 16, TTL: time.Hour})
	if e != nil {
		t.Fatal(e)
	}
	for attempt := 0; attempt < 2; attempt++ {
		r, e := openNative(context.Background(), SessionRef{"cursor", "text-session", path}, manager)
		if e != nil {
			t.Fatal(e)
		}
		ss, _ := r.Catalogue()
		if e = r.HydrateEntries(ss[0].Conversation, nil, false); e != nil {
			t.Fatal(e)
		}
		if ss[0].Conversation[1].Text != answer {
			t.Fatal("lost transcript text")
		}
		if len(ss[0].Calls) != 0 {
			t.Fatal("inferred plaintext tool execution")
		}
		if attempt == 1 && r.Metrics().CacheBytes == 0 {
			t.Fatal("no warm cache")
		}
		r.Close()
	}
}

func TestGeminiPrefersDisplayResultAndRecordsOutcomes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session-display.json")
	doc := map[string]any{"sessionId": "display", "messages": []any{map[string]any{"id": "u", "type": "user", "content": "test"}, map[string]any{"id": "c", "type": "gemini", "toolCalls": []any{map[string]any{"id": "t", "name": "run_shell_command", "args": map[string]any{"command": "false"}, "status": "error", "result": "model-facing summary", "resultDisplay": map[string]any{"output": "full display output", "exitCode": 1, "truncated": true}}}}}}
	data, _ := json.Marshal(doc)
	os.WriteFile(path, data, 0600)
	r, e := openNative(context.Background(), SessionRef{"gemini", "display", path}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	ss, _ := r.Catalogue()
	call := ss[0].Calls[0]
	if call.ExitCode == nil || *call.ExitCode != 1 || !call.Failed() || call.ResultTruncated == nil || !*call.ResultTruncated || ss[0].Coverage.Summary.TruncatedResults != 1 {
		t.Fatal("lost recorded outcomes")
	}
	if e = r.HydrateCall(&call, false); e != nil {
		t.Fatal(e)
	}
	if call.OutputText() != "full display output" {
		t.Fatal(call.OutputText())
	}
}

func TestGeminiSourceDetectionAfterCopyingFile(t *testing.T) {
	for _, extension := range []string{".json", ".jsonl"} {
		path := filepath.Join(t.TempDir(), "copied-history"+extension)
		data := `{"sessionId":"copied-session","messages":[]}`
		if extension == ".jsonl" {
			data = `{"sessionId":"copied-session"}` + "\n"
		}
		os.WriteFile(path, []byte(data), 0600)
		ref, e := DetectSource(path)
		if e != nil || ref.Provider != "gemini" || ref.ID != "copied-session" {
			t.Fatal(ref, e)
		}
	}
}
