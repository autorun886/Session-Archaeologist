package history

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"session-archaeologist/internal/cache"
)

const codexFixtureID = "01a21ce6-0190-7353-921d-a18d7234db89"
const claudeFixtureID = "f7cc32fa-57aa-4888-9d36-5f4c92ddecfe"

func writeLog(t *testing.T, rows []any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	var b bytes.Buffer
	for _, row := range rows {
		raw, e := json.Marshal(row)
		if e != nil {
			t.Fatal(e)
		}
		b.Write(raw)
		b.WriteString("\r\n")
	}
	if e := os.WriteFile(path, b.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	return path
}
func cx(typ, id string, values map[string]any) map[string]any {
	p := map[string]any{"type": typ, "id": id}
	for k, v := range values {
		p[k] = v
	}
	return map[string]any{"type": "response_item", "timestamp": "2026-11-27T10:00:00Z", "payload": p}
}
func cl(typ, id, parent string, content any) map[string]any {
	return map[string]any{"type": typ, "uuid": id, "parentUuid": parent, "sessionId": claudeFixtureID, "timestamp": "2026-11-27T10:00:00Z", "message": map[string]any{"role": typ, "content": content}}
}
func openTestLog(t *testing.T, provider, id, path string, c *cache.Manager) *LogReader {
	t.Helper()
	r, e := OpenLog(context.Background(), SessionRef{provider, id, path}, c)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(r.Close)
	return r
}

func TestCodexNativeRecordsCacheResultsAndPartialTail(t *testing.T) {
	output := "Process exited with code 7\n" + strings.Repeat("原始输出\u2028🙂", 15000)
	rows := []any{
		map[string]any{"type": "session_meta", "payload": map[string]any{"id": codexFixtureID, "cwd": "D:/fixture"}},
		map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": "question"}},
		cx("message", "u", map[string]any{"role": "user", "content": []any{map[string]any{"type": "input_text", "text": "question"}}}),
		cx("message", "start", map[string]any{"role": "assistant", "phase": "commentary", "content": []any{map[string]any{"type": "output_text", "text": "starting"}}}),
		cx("function_call", "fc", map[string]any{"call_id": "call1", "name": "exec_command", "arguments": `{"command":"echo original"}`}),
		cx("reasoning", "reasoning", map[string]any{"encrypted_content": "opaque"}),
		cx("function_call_output", "fo", map[string]any{"call_id": "call1", "output": output}),
		cx("message", "done", map[string]any{"role": "assistant", "phase": "final_answer", "content": []any{map[string]any{"type": "output_text", "text": "done"}}}),
		map[string]any{"type": "compacted", "payload": map[string]any{"message": "summary"}},
		cx("custom_tool_call", "custom", map[string]any{"call_id": "call2", "name": "apply_patch", "input": "*** Begin Patch\n*** Add File: notes.txt\n+content\n*** End Patch"}),
		cx("custom_tool_call_output", "custom_result", map[string]any{"call_id": "call2", "output": []any{map[string]any{"type": "input_text", "text": "applied"}}}),
		cx("message", "after", map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "finished"}}}),
	}
	path := writeLog(t, rows)
	f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = f.WriteString(`{"type":"event_msg","payload":`)
	f.Close()
	cfg := cache.Defaults(filepath.Join(t.TempDir(), "cache"))
	manager, e := cache.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	r := openTestLog(t, "codex", codexFixtureID, path, manager)
	ss, e := r.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	s := ss[0]
	if len(s.Calls) != 2 || len(s.Conversation) != 5 || s.Coverage.Summary.Compactions != 1 || s.Calls[0].ReplyID != "done@0" || s.Calls[0].ExitCode == nil || *s.Calls[0].ExitCode != 7 {
		t.Fatalf("wrong native reconstruction: %+v", s)
	}
	if len(s.Calls[0].ResultSources) != 1 || s.Calls[0].ResultSources[0].Line != 7 || s.Calls[0].ResultSources[0].ByteLength < 65536 {
		t.Fatal("large JSONL result or line reference lost")
	}
	call := s.Calls[0]
	if e = r.HydrateCall(&call, false); e != nil {
		t.Fatal(e)
	}
	if call.OutputText() != output || string(call.Input) != `{"command":"echo original"}` {
		t.Fatal("native input/output changed")
	}
	var raw struct {
		Format  string           `json:"format"`
		Call    map[string]any   `json:"call"`
		Results []map[string]any `json:"results"`
	}
	if e = json.Unmarshal(call.RawPart(), &raw); e != nil {
		t.Fatal(e)
	}
	if raw.Format != "linked_original_records" || raw.Call["type"] != "response_item" || raw.Results[0]["type"] != "response_item" {
		t.Fatal("full native call/result records omitted")
	}
	r.Close()
	manager2, _ := cache.New(cfg)
	warm := openTestLog(t, "codex", codexFixtureID, path, manager2)
	cached, e := warm.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	if warm.Metrics().DecodedMessages != 0 || manager2.Stats().DiskHits != 1 || cached[0].Calls[0].ReplyID != "done@0" {
		t.Fatal("native cache reread history or changed association")
	}
	for _, message := range cached[0].Messages {
		if len(message.Raw) > 0 {
			t.Fatal("native cache retained source payload")
		}
	}
	f, e = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, _ = f.WriteString("{\"type\":\"token_count\"}}\n")
	f.Close()
	if e = warm.HydrateCall(&call, false); e != nil || call.OutputText() != output {
		t.Fatal("tail append changed pinned evidence")
	}
	next := openTestLog(t, "codex", codexFixtureID, path, manager2)
	updated, e := next.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	if next.Metrics().DecodedMessages == 0 || len(updated[0].Messages) != len(rows)+1 {
		t.Fatal("append did not invalidate native catalogue")
	}
}

func TestClaudeToolResultUsersBranchesAndCompaction(t *testing.T) {
	result := cl("user", "result", "a", []any{map[string]any{"type": "tool_result", "tool_use_id": "tool1", "content": "failure output", "is_error": true}})
	result["toolUseResult"] = map[string]any{"exitCode": 1, "truncated": true, "stdout": "failure output"}
	compact := cl("user", "compact", "old-final", "summary")
	compact["isCompactSummary"] = true
	rows := []any{
		cl("user", "u", "", "first question"),
		cl("assistant", "a", "u", []any{map[string]any{"type": "text", "text": "starting"}, map[string]any{"type": "tool_use", "id": "tool1", "name": "Bash", "input": map[string]any{"command": "example"}}}),
		result,
		cl("assistant", "final", "result", []any{map[string]any{"type": "text", "text": "first answer"}}),
		cl("user", "u2", "final", "second question"),
		cl("assistant", "fork-call", "u", []any{map[string]any{"type": "tool_use", "id": "tool2", "name": "Read", "input": map[string]any{"file_path": "D:/file.txt"}}}),
		cl("user", "fork-result", "fork-call", []any{map[string]any{"type": "tool_result", "tool_use_id": "tool2", "content": []any{map[string]any{"type": "text", "text": "contents"}, map[string]any{"type": "image", "source": map[string]any{"data": "opaque"}}}}}),
		cl("assistant", "new-final", "u2", []any{map[string]any{"type": "text", "text": "second answer"}}),
		cl("assistant", "old-final", "fork-result", []any{map[string]any{"type": "text", "text": "old branch answer"}}),
		compact,
	}
	path := writeLog(t, rows)
	r := openTestLog(t, "claude", claudeFixtureID, path, nil)
	ss, e := r.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	s := ss[0]
	users := 0
	for _, e := range s.Conversation {
		if e.Role == "user" {
			users++
		}
	}
	if users != 2 || len(s.Calls) != 2 || s.Calls[0].ReplyID != "final@0" || s.Calls[1].ReplyID != "old-final@0" || s.Calls[1].UserID != "u" {
		t.Fatal("tool-result users or fork ancestry mixed with direct dialogue")
	}
	if s.Calls[0].Status != "error" || s.Calls[0].ExitCode == nil || *s.Calls[0].ExitCode != 1 || s.Coverage.Summary.TruncatedResults != 1 || s.Coverage.Summary.Compactions != 1 || s.Coverage.Summary.NonTextBlocks != 1 {
		t.Fatal("native status or coverage fields lost")
	}
	c := s.Calls[0]
	if e = r.HydrateCall(&c, false); e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(c.RawPart(), []byte("toolUseResult")) || c.OutputText() != "failure output" {
		t.Fatal("native result metadata dropped")
	}
	c = s.Calls[1]
	if e = r.HydrateCall(&c, false); e != nil || !strings.Contains(c.OutputText(), "contents") {
		t.Fatal("structured result text lost")
	}
}

func TestCodexEventFallbackAndMalformedMiddle(t *testing.T) {
	rows := []any{map[string]any{"type": "session_meta", "payload": map[string]any{"id": codexFixtureID}}, map[string]any{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": "legacy question"}}, cx("message", "answer", map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "answer"}}})}
	path := writeLog(t, rows)
	r := openTestLog(t, "codex", codexFixtureID, path, nil)
	ss, e := r.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	if len(ss[0].Conversation) != 2 || ss[0].Conversation[0].Role != "user" {
		t.Fatal("event fallback duplicated or omitted messages")
	}
	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	_ = os.WriteFile(bad, []byte("{bad}\n{}\n"), 0600)
	b := openTestLog(t, "codex", codexFixtureID, bad, nil)
	if _, e = b.Catalogue(); e == nil {
		t.Fatal("malformed middle record silently skipped")
	}
}
