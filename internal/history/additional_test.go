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

	"github.com/klauspost/compress/zstd"
	"session-archaeologist/internal/cache"
)

func additionalFixture(t *testing.T, p string) (SessionRef, Roots, string) {
	t.Helper()
	root := t.TempDir()
	output := strings.Repeat("完整工具结果🙂\n", 9000)
	encoded, _ := json.Marshal(output)
	user := strings.Repeat("用户请求🙂", 100)
	u, _ := json.Marshal(user)
	answer := strings.Repeat("Verified answer. ", 80)
	a, _ := json.Marshal(answer)
	pi := `{"type":"session","id":"fixture","cwd":"D:/project","version":3}
{"type":"message","id":"u","message":{"role":"user","content":USER}}
{"type":"message","id":"c","message":{"role":"assistant","content":[{"type":"toolCall","id":"native","name":"bash","arguments":{"command":"echo fixture"}}]}}
{"type":"message","id":"r","message":{"role":"toolResult","toolCallId":"native","content":[{"type":"text","text":OUTPUT}],"isError":false}}
{"type":"message","id":"a","message":{"role":"assistant","content":[{"type":"thinking","thinking":"private reasoning"},{"type":"text","text":ANSWER}]}}
`
	paths := map[string]string{"pi": "sessions/project/session.jsonl", "omp": "sessions/project/session.jsonl", "openclaw": "agents/main/sessions/fixture.jsonl", "hermes": "sessions/fixture.jsonl", "codebuddy": "projects/project/fixture.jsonl", "workbuddy": "projects/project/fixture.jsonl", "dsh": "sessions/project/fixture/session.v4.jsonl.zstd", "kimi": "sessions/project/fixture/agents/main/wire.jsonl", "agy": "antigravity-cli/brain/fixture/.system_generated/logs/transcript_full.jsonl"}
	body := pi
	switch p {
	case "hermes":
		body = `{"session_id":"fixture","role":"user","content":USER}
{"role":"assistant","tool_calls":[{"id":"native","function":{"name":"bash","arguments":"{\"command\":\"echo fixture\"}"}}]}
{"role":"tool","tool_call_id":"native","content":OUTPUT}
{"role":"assistant","content":ANSWER}
`
	case "codebuddy", "workbuddy":
		body = `{"type":"session-meta","sessionId":"fixture","cwd":"D:/project"}
{"type":"message","id":"u","role":"user","content":[{"type":"input_text","text":USER}]}
{"type":"function_call","id":"c","callId":"native","name":"bash","arguments":"{\"command\":\"echo fixture\"}"}
{"type":"function_call_result","id":"r","callId":"native","status":"completed","output":{"text":OUTPUT}}
{"type":"message","id":"a","role":"assistant","content":[{"type":"output_text","text":ANSWER}]}
`
	case "dsh":
		body = `{"type":"session","id":"fixture","cwd":"D:/project"}
{"type":"user/message","seq":1,"data":{"id":"u","content":[{"type":"text","text":USER}]}}
{"type":"assistant/message","seq":2,"data":{"message":{"id":"c","content":[{"type":"tool-call","id":"native","name":"bash","arguments":"{\"command\":\"echo fixture\"}"}]}}}
{"type":"tool/result","seq":3,"data":{"message":{"id":"r","role":"tool","toolCallId":"native","content":[{"type":"text","text":OUTPUT}],"isError":false}}}
{"type":"assistant/message","seq":4,"data":{"message":{"id":"a","content":[{"type":"text","text":ANSWER}]}}}
`
	case "kimi":
		body = `{"type":"context.append_message","message":{"role":"user","content":[{"type":"text","text":"ignore duplicate model projection"}]}}
{"type":"agent.message.appended","message":{"message":{"role":"user","content":[{"type":"text","text":USER}]}}}
{"type":"agent.message.appended","message":{"message":{"role":"assistant","content":[],"toolCalls":[{"id":"native","name":"bash","arguments":"{\"command\":\"echo fixture\"}"}]}}}
{"type":"agent.message.appended","message":{"message":{"role":"tool","toolCallId":"native","content":[{"type":"text","text":OUTPUT}]}}}
{"type":"agent.message.appended","message":{"message":{"role":"assistant","content":[{"type":"text","text":ANSWER}]}}}
`
	case "agy":
		body = `{"step_index":0,"type":"USER_INPUT","content":USER}
{"step_index":1,"type":"PLANNER_RESPONSE","tool_calls":[{"id":"native","function":{"name":"bash","arguments":"{\"command\":\"echo fixture\"}"}}]}
{"step_index":2,"type":"GENERIC","status":"DONE","content":OUTPUT}
{"step_index":3,"type":"PLANNER_RESPONSE","content":ANSWER}
`
	}
	body = strings.NewReplacer(":OUTPUT", ":"+string(encoded), ":USER", ":"+string(u), ":ANSWER", ":"+string(a)).Replace(body)
	path := filepath.Join(root, filepath.FromSlash(paths[p]))
	os.MkdirAll(filepath.Dir(path), 0755)
	data := []byte(body)
	if p == "dsh" {
		w, e := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
		if e != nil {
			t.Fatal(e)
		}
		first := bytes.IndexByte(data, '\n') + 1
		data = append(w.EncodeAll(data[:first], nil), w.EncodeAll(data[first:], nil)...)
		w.Close()
	}
	if e := os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	return SessionRef{p, "fixture", path}, Roots{Additional: map[string]string{p: root}}, output
}

func TestAdditionalJournalProvidersCompleteEvidence(t *testing.T) {
	for _, p := range []string{"pi", "omp", "openclaw", "hermes", "codebuddy", "workbuddy", "dsh", "kimi", "agy"} {
		t.Run(p, func(t *testing.T) {
			ref, roots, output := additionalFixture(t, p)
			items, warnings, e := Discover(context.Background(), roots, DiscoveryOptions{Provider: p})
			if e != nil || len(warnings) > 0 || len(items) != 1 || items[0].SessionID != Qualified(p, "fixture") {
				t.Fatalf("discovery: %#v %#v %v", items, warnings, e)
			}
			c, e := cache.New(cache.Defaults(filepath.Join(t.TempDir(), "catalogue")))
			if e != nil {
				t.Fatal(e)
			}
			for pass := 0; pass < 2; pass++ {
				r, e := openNative(context.Background(), ref, c)
				if e != nil {
					t.Fatal(e)
				}
				sessions, e := r.Catalogue()
				if e != nil {
					t.Fatal(e)
				}
				s := sessions[0]
				if len(s.Conversation) != 2 || len(s.Calls) != 1 {
					t.Fatalf("dialogue=%d calls=%d", len(s.Conversation), len(s.Calls))
				}
				if e = r.HydrateEntries(s.Conversation, s.Calls, true); e != nil {
					t.Fatal(e)
				}
				if strings.Contains(s.Conversation[1].Text, "private reasoning") || len(s.Conversation[0].Text) < 300 {
					t.Fatal("dialogue hydration mixed or lost original text")
				}
				call := s.Calls[0]
				if e = r.HydrateCall(&call, false); e != nil {
					t.Fatal(e)
				}
				if call.Result.Text != output {
					t.Fatalf("result mismatch: %d/%d", len(call.Result.Text), len(output))
				}
				if string(call.Input) != `{"command":"echo fixture"}` {
					t.Fatalf("input: %s", call.Input)
				}
				if !bytes.Contains(call.Raw, []byte(`"results"`)) {
					t.Fatal("original result record absent")
				}
				r.Close()
			}
			status, e := c.Status()
			if e != nil || status.Entries != 1 || status.DiskBytes > int64(len(output)/4) {
				t.Fatalf("oversized catalogue: %#v %v", status, e)
			}
		})
	}
}

func TestAdditionalSQLiteProviders(t *testing.T) {
	for _, p := range []string{"hermes", "mcode", "zcode"} {
		t.Run(p, func(t *testing.T) {
			root := t.TempDir()
			path := additionalDB(p, root)
			os.MkdirAll(filepath.Dir(path), 0755)
			db, e := sql.Open("sqlite", path)
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			output := strings.Repeat("sqlite original output🙂", 800)
			exec := func(q string, args ...any) {
				t.Helper()
				if _, e := db.Exec(q, args...); e != nil {
					t.Fatal(e)
				}
			}
			switch p {
			case "hermes":
				exec(`CREATE TABLE sessions(id TEXT,title TEXT,cwd TEXT);INSERT INTO sessions VALUES('fixture','Fixture','D:/project');CREATE TABLE messages(id INTEGER,session_id TEXT,role TEXT,content TEXT,tool_calls TEXT,tool_call_id TEXT)`)
				exec(`INSERT INTO messages VALUES(1,'fixture','user','Inspect',NULL,NULL),(2,'fixture','assistant',NULL,'[{"id":"native","function":{"name":"bash","arguments":"{\"command\":\"echo fixture\"}"}}]',NULL)`)
				exec(`INSERT INTO messages VALUES(3,'fixture','tool',?,NULL,'native'),(4,'fixture','assistant','Verified',NULL,NULL)`, output)
			case "mcode":
				exec(`CREATE TABLE local_runtime_sessions(session_id TEXT,title TEXT,workspace_dir TEXT,visibility TEXT,archived INTEGER,parent_session_id TEXT,session_kind TEXT);INSERT INTO local_runtime_sessions VALUES('fixture','Fixture','D:/project','visible',0,NULL,'interactive');CREATE TABLE local_runtime_message_row_migrations(session_id TEXT);INSERT INTO local_runtime_message_row_migrations VALUES('fixture');CREATE TABLE local_runtime_message_rows(id INTEGER,session_id TEXT,role TEXT,data_json TEXT);INSERT INTO local_runtime_message_rows VALUES(1,'fixture','user','{"msg_content":"Inspect"}'),(2,'fixture','assistant','{"msg_content":"Verified"}')`)
			case "zcode":
				exec(`CREATE TABLE session(id TEXT,title TEXT,directory TEXT,time_deleted INTEGER,parent_id TEXT,task_type TEXT);INSERT INTO session VALUES('fixture','Fixture','D:/project',NULL,NULL,'interactive');CREATE TABLE message(id TEXT,session_id TEXT,sequence INTEGER,data TEXT);INSERT INTO message VALUES('u','fixture',0,'{"role":"user"}'),('a','fixture',1,'{"role":"assistant"}');CREATE TABLE part(id TEXT,message_id TEXT,session_id TEXT,sequence INTEGER,data TEXT);INSERT INTO part VALUES('p1','u','fixture',0,'{"type":"text","text":"Inspect"}'),('p2','a','fixture',1,'{"type":"text","text":"Verified"}')`)
				v, _ := json.Marshal(map[string]any{"type": "tool", "callID": "native", "tool": "bash", "state": map[string]any{"status": "completed", "input": map[string]any{"command": "echo fixture"}, "output": output}})
				exec(`INSERT INTO part VALUES('pt','a','fixture',0,?)`, string(v))
			}
			items, warnings, e := Discover(context.Background(), Roots{Additional: map[string]string{p: root}}, DiscoveryOptions{Provider: p})
			if e != nil || len(warnings) > 0 || len(items) != 1 {
				t.Fatalf("discover %#v %#v %v", items, warnings, e)
			}
			r, e := openNative(context.Background(), SessionRef{p, "fixture", path}, nil)
			if e != nil {
				t.Fatal(e)
			}
			defer r.Close()
			sessions, e := r.Catalogue()
			if e != nil {
				t.Fatal(e)
			}
			s := sessions[0]
			if len(s.Conversation) != 2 {
				t.Fatalf("dialogue %#v", s.Conversation)
			}
			if p == "mcode" {
				if len(s.Calls) != 0 {
					t.Fatal("display rows fabricated tools")
				}
				return
			}
			if len(s.Calls) != 1 {
				t.Fatalf("calls %#v", s.Calls)
			}
			c := s.Calls[0]
			if e = r.HydrateCall(&c, false); e != nil {
				t.Fatal(e)
			}
			if c.Result.Text != output || string(c.Input) != `{"command":"echo fixture"}` {
				t.Fatalf("evidence %s %d", c.Input, len(c.Result.Text))
			}
		})
	}
}

func TestDshIncompleteFrameAndGenerationSelection(t *testing.T) {
	ref, roots, output := additionalFixture(t, "dsh")
	writer, e := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if e != nil {
		t.Fatal(e)
	}
	frame := writer.EncodeAll([]byte("{\"pending\":true}\n"), nil)
	writer.Close()
	f, e := os.OpenFile(ref.File, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.Write(frame[:len(frame)/2])
	f.Close()
	older := filepath.Join(filepath.Dir(ref.File), "session.v3.jsonl")
	os.WriteFile(older, []byte("{\"type\":\"session\",\"id\":\"fixture\"}\n"), 0600)
	items, warnings, e := Discover(context.Background(), roots, DiscoveryOptions{Provider: "dsh"})
	if e != nil || len(warnings) > 0 || len(items) != 1 || items[0].File != ref.File {
		t.Fatalf("generation %#v %#v %v", items, warnings, e)
	}
	r, e := openNative(context.Background(), ref, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	sessions, e := r.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	s := sessions[0]
	call := s.Calls[0]
	if e = r.HydrateCall(&call, false); e != nil {
		t.Fatal(e)
	}
	if call.Result.Text != output {
		t.Fatal("partial tail changed earlier evidence")
	}
	found := false
	for _, item := range s.Coverage.Items {
		found = found || item.Kind == "incomplete_tail"
	}
	if !found {
		t.Fatal("partial frame was not reported")
	}
}
func TestAgyLatestStepAndIndexOnlyBoundary(t *testing.T) {
	ref, _, _ := additionalFixture(t, "agy")
	f, e := os.OpenFile(ref.File, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	f.WriteString("{\"step_index\":2,\"type\":\"GENERIC\",\"status\":\"DONE\",\"exit_code\":7,\"truncated\":true,\"content\":\"latest result\"}\n")
	f.Close()
	r, e := openNative(context.Background(), ref, nil)
	if e != nil {
		t.Fatal(e)
	}
	sessions, e := r.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	s := sessions[0]
	call := s.Calls[0]
	if e = r.HydrateCall(&call, false); e != nil {
		t.Fatal(e)
	}
	if call.Result.Text != "latest result" || call.Status != "error" || call.ResultTruncated == nil || !*call.ResultTruncated || len(s.Messages) != 5 {
		t.Fatalf("step revision %+v, messages=%d", call, len(s.Messages))
	}
	r.Close()
	root := t.TempDir()
	path := filepath.Join(root, "antigravity-cli", "conversation_summaries.db")
	os.MkdirAll(filepath.Dir(path), 0755)
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`CREATE TABLE conversation_summaries(conversation_id TEXT,title TEXT);INSERT INTO conversation_summaries VALUES('binary-only','Binary session')`); e != nil {
		t.Fatal(e)
	}
	db.Close()
	items, warnings, e := Discover(context.Background(), Roots{Additional: map[string]string{"agy": root}}, DiscoveryOptions{Provider: "agy"})
	if e != nil || len(warnings) > 0 || len(items) != 1 {
		t.Fatalf("index %#v %#v %v", items, warnings, e)
	}
	r, e = openNative(context.Background(), SessionRef{"agy", "binary-only", path}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	sessions, e = r.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	s = sessions[0]
	if len(s.Conversation) != 0 || len(s.Calls) != 0 || len(s.Coverage.Items) != 1 || s.Coverage.Items[0].Kind != "metadata_only" {
		t.Fatal("index fabricated evidence")
	}
}
