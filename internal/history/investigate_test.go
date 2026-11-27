package history

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestCoverageOverviewAndContextBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sources.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{
		`CREATE TABLE session_v2(id TEXT,title TEXT,directory TEXT,parent_id TEXT,fork_session_id TEXT,fork_boundary TEXT)`,
		`CREATE TABLE session_message(id TEXT,session_id TEXT,type TEXT,seq INTEGER,time_created INTEGER,data TEXT)`,
		`CREATE TABLE job(session_id TEXT,child_session_id TEXT)`,
		`CREATE TABLE blob_ref(session_id TEXT,hash TEXT)`,
		`INSERT INTO session_v2 VALUES('ses_a','A','D:/project',NULL,'ses_missing',NULL),('ses_child','child','D:/project','ses_a',NULL,NULL),('ses_fork','fork','D:/project',NULL,'ses_a',NULL),('ses_link','link','D:/project',NULL,NULL,NULL),('ses_job','job','D:/project',NULL,NULL,NULL)`,
		`INSERT INTO job VALUES('ses_a','ses_job')`,
		`INSERT INTO blob_ref VALUES('ses_a','hash1'),('ses_a','hash2')`,
	} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	rows := []struct {
		id, typ string
		seq     int
		raw     string
	}{
		{"u", "user", 0, `{"text":"investigate","files":[{"url":"file:///D:/attachment"}]}`},
		{"a1", "assistant", 10, `{"content":[{"type":"text","text":"starting"},{"type":"tool","id":"write-call","name":"write","state":{"status":"completed","input":{"path":"D:/report.txt","content":"document"},"content":[{"type":"text","text":"written"},{"type":"image"},{"type":"image"}],"metadata":{"exit":0,"truncated":false,"outputPath":"D:/external-output","sessionID":"ses_link"}}}]}`},
		{"a2", "assistant", 11, `{"content":[{"type":"tool","id":"shell-call","name":"shell","state":{"status":"completed","input":{"command":"example"},"content":[{"type":"text","text":"failed"}],"metadata":{"exit":7,"truncated":true}}}]}`},
		{"compact", "compaction", 20, `{"status":"completed","summary":"summary"}`},
		{"a3", "assistant", 30, `{"content":[{"type":"text","text":"finished"}]}`},
		{"u2", "user", 40, `{"text":"next"}`},
		{"a4", "assistant", 50, `{"content":[{"type":"tool","name":"shell","state":{"status":"error","input":{},"error":"tool failed"}}]}`},
	}
	for _, r := range rows {
		if _, e = db.Exec(`INSERT INTO session_message VALUES(?,'ses_a',?,?,?,?)`, r.id, r.typ, r.seq, r.seq, r.raw); e != nil {
			t.Fatal(e)
		}
	}
	db.Close()
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	ss, e := store.Load(context.Background(), []string{"ses_a", "ses_link"})
	if e != nil {
		t.Fatal(e)
	}
	c := ss[0].Coverage.Summary
	if c.Records != 7 || *c.FirstSeq != 0 || *c.LastSeq != 50 || c.Compactions != 1 || c.TruncatedResults != 1 || c.NonTextBlocks != 2 || c.UserAttachments != 1 || c.BlobReferences != 2 || c.RelatedSessions != 5 || c.UnselectedRelatedSessions != 4 || c.ExternalOutputs != 1 || c.UnansweredCalls != 1 {
		t.Fatalf("wrong source inventory: %+v", c)
	}
	missing, selected := false, false
	for _, item := range ss[0].Coverage.Items {
		if item.ID == "ses_missing" && item.Exists != nil && !*item.Exists {
			missing = true
		}
		if item.ID == "ses_link" && item.Selected {
			selected = true
		}
	}
	if !missing || !selected || c.ReadTracking != "not_tracked" {
		t.Fatal("missing source or selection/read distinction lost")
	}
	v := Overviews(ss, Scope{SessionID: "ses_a", UserID: "u"})
	if len(v) != 1 || v[0].Calls != 2 || v[0].NonzeroExits != 1 || v[0].ToolErrors != 0 || v[0].Compactions != 1 || v[0].StartSeq != 0 || v[0].FileOperationsTotal != 1 || v[0].Files[0].Path != "D:/report.txt" {
		t.Fatalf("wrong execution overview: %+v", v)
	}
	w, e := Context(ss, "a2@0", 1, 2)
	if e != nil {
		t.Fatal(e)
	}
	if len(w.Events) != 4 || w.Events[0].ID != "a1@1" || w.Events[1].ID != "a2@0" || w.Events[2].Type != "compaction" || w.Events[3].ID != "a3@0" {
		t.Fatalf("window crossed the wrong boundaries: %+v", w)
	}
	w, e = Context(ss, "a1", 0, 0)
	if e != nil || len(w.Events) != 2 {
		t.Fatal("message anchor did not include all parts")
	}
	w, e = Context(ss, "write-call", 0, 0)
	if e != nil || len(w.Events) != 1 || w.Events[0].ID != "a1@1" {
		t.Fatal("native tool ID anchor failed")
	}
	if _, e = Context(ss, "missing", 0, 0); e == nil {
		t.Fatal("missing anchor accepted")
	}
	w, e = Context(ss, "a2@0", int(^uint(0)>>1), int(^uint(0)>>1))
	if e != nil || len(w.Events) != len(ss[0].Events) {
		t.Fatal("large context window overflowed")
	}
	if _, e = Context(ss, "a2@0", -1, 0); e == nil {
		t.Fatal("negative context window accepted")
	}
}
