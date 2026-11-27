package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
)

// A real SQLite fixture checks ordering, snapshots, read-only access and session
// isolation rather than depending on the developer's private history.
func TestStoreAndProgressiveAssociation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE session_v2(id TEXT PRIMARY KEY,title TEXT,directory TEXT,parent_id TEXT,fork_session_id TEXT,fork_boundary TEXT)`,
		`CREATE TABLE session_message(id TEXT,session_id TEXT,type TEXT,seq INTEGER,time_created INTEGER,data TEXT)`,
		`CREATE TABLE session_part(message_id TEXT,session_id TEXT,ordinal INTEGER,data TEXT)`,
		`INSERT INTO session_v2(id,title,directory) VALUES('ses_a','A','D:/项目'),('ses_b','B','D:/other')`,
	} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(sid, id, typ string, seq int, raw string) {
		t.Helper()
		if _, e := db.Exec(`INSERT INTO session_message VALUES(?,?,?,?,?,?)`, id, sid, typ, seq, seq, raw); e != nil {
			t.Fatal(e)
		}
	}
	tool := `{"type":"tool","id":"native_a","name":"bash","state":{"status":"completed","input":{"command":"echo 中文"},"content":[{"type":"text","text":"完整输出\n第二行"}],"metadata":{"truncated":false}}}`
	insert("ses_a", "u1", "user", 1, `{"text":"检查项目"}`)
	insert("ses_a", "a1", "assistant", 2, `{"content":[{"type":"reasoning","text":"hidden from dialogue"},{"type":"text","text":"先检查"},`+tool+`,{"type":"text","text":"检查结束"}]}`)
	insert("ses_a", "compact", "compaction", 3, `{"status":"completed","summary":"summary is not the original evidence"}`)
	insert("ses_a", "a2", "assistant", 4, `{"content":[`+tool+`]}`)
	insert("ses_a", "u2", "user", 5, `{"text":"新问题"}`)
	insert("ses_a", "a3", "assistant", 6, `{"content":[{"type":"text","text":"新回答"}]}`)
	insert("ses_b", "u3", "user", 1, `{"text":"other session"}`)
	insert("ses_b", "b1", "assistant", 2, `{"content":[]}`)
	if _, err = db.Exec(`INSERT INTO session_part VALUES('b1','ses_b',0,?),('b1','ses_b',1,'{"type":"text","text":"normalized answer"}')`, tool); err != nil {
		t.Fatal(err)
	}
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ss, err := store.Load(context.Background(), []string{"ses_a", "ses_b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 2 || ss[0].ID != "ses_a" || ss[1].ID != "ses_b" {
		t.Fatalf("wrong session order: %+v", ss)
	}
	a := ss[0]
	if len(a.Conversation) != 6 {
		t.Fatalf("unexpected conversation entries: %+v", a.Conversation)
	}
	if len(a.Conversation[1].CallIDs) != 0 {
		t.Fatal("call following a text was associated backwards")
	}
	if a.Calls[0].ReplyID != "a1@3" || a.Calls[0].UserID != "u1" {
		t.Fatalf("wrong association: %+v", a.Calls[0])
	}
	if a.Calls[1].ReplyID != "" {
		t.Fatal("unanswered call leaked into a new user request")
	}
	if len(a.Conversation[5].CallIDs) != 0 {
		t.Fatal("new answer has calls from previous request")
	}
	if string(a.Calls[0].RawPart()) != tool {
		t.Fatal("original tool JSON changed")
	}
	var decoded map[string]any
	if json.Unmarshal(a.Calls[0].RawPart(), &decoded) != nil {
		t.Fatal("invalid raw JSON")
	}
	if ss[1].Calls[0].ReplyID != "b1@1" || ss[1].Calls[0].Source.Table != "session_part" {
		t.Fatal("normalized parts not reconstructed")
	}
	window, e := Context(ss, "b1", 0, 0)
	if e != nil || len(window.Events) != 2 || window.Events[0].Source.Table != "session_part" {
		t.Fatal("normalized parts missing from context")
	}
	if _, err = store.db.Exec(`DELETE FROM session_message`); err == nil {
		t.Fatal("source database opened writable")
	}
	if _, err = store.Load(context.Background(), []string{"ses_missing"}); err == nil {
		t.Fatal("missing session silently accepted")
	}
}

func TestMalformedEvidenceReportsMessage(t *testing.T) {
	s := Session{ID: "ses_bad", Messages: []Message{{ID: "broken", Type: "assistant", Raw: json.RawMessage(`{`)}}}
	if err := assemble(&s, nil); err == nil {
		t.Fatal("malformed source silently ignored")
	}
}
