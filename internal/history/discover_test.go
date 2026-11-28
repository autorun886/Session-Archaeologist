package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDiscoverFiltersOrderingAndCancellation(t *testing.T) {
	dir := t.TempDir()
	roots := Roots{DB: filepath.Join(dir, "opencode.db"), Codex: filepath.Join(dir, "codex"), Claude: filepath.Join(dir, "claude")}
	db, e := sql.Open("sqlite", roots.DB)
	if e != nil {
		t.Fatal(e)
	}
	for _, q := range []string{`CREATE TABLE session_v2(id,title,directory,time_updated)`, `INSERT INTO session_v2 VALUES('ses_a','database task','D:/project',100)`} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	db.Close()
	ids := []string{"01a21ce6-0190-7353-921d-a18d7234db89", "f7cc32fa-57aa-4888-9d36-5f4c92ddecfe"}
	for i, provider := range []string{"codex", "claude"} {
		path := filepath.Join(roots.Codex, "sessions", "rollout-"+ids[i]+".jsonl")
		records := []any{map[string]any{"type": "session_meta", "payload": map[string]any{"id": ids[i], "cwd": "D:/project"}}, map[string]any{"type": "response_item", "payload": map[string]any{"role": "user", "content": []any{map[string]any{"text": "Find the regression"}}}}}
		if provider == "claude" {
			path = filepath.Join(roots.Claude, "projects", "p", ids[i]+".jsonl")
			records = []any{map[string]any{"type": "user", "sessionId": ids[i], "cwd": "D:/project/sub", "message": map[string]any{"content": "Fix the regression"}}}
		}
		os.MkdirAll(filepath.Dir(path), 0755)
		f, _ := os.Create(path)
		for _, r := range records {
			json.NewEncoder(f).Encode(r)
		}
		f.Close()
		modified := time.Unix(int64(100+i), 0)
		os.Chtimes(path, modified, modified)
	}
	items, warnings, e := Discover(context.Background(), roots, DiscoveryOptions{})
	if e != nil || len(items) != 3 || len(warnings) != 0 {
		t.Fatalf("%v %v %v", items, warnings, e)
	}
	if items[0].Provider != "claude" || items[2].Provider != "opencode" {
		t.Fatal("wrong order", items)
	}
	items, _, e = Discover(context.Background(), roots, DiscoveryOptions{Project: "D:/project", Query: "regression", Recent: 1})
	if e != nil || len(items) != 1 || items[0].Provider != "claude" {
		t.Fatal(items, e)
	}
	items, _, e = Discover(context.Background(), roots, DiscoveryOptions{Provider: "codex", Project: "D:/project"})
	if e != nil || len(items) != 1 || items[0].Directory != "D:/project" {
		t.Fatal(items, e)
	}
	items, _, _ = Discover(context.Background(), roots, DiscoveryOptions{Project: "D:/project-other"})
	if len(items) != 0 {
		t.Fatal("matched neighboring directory")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, e = Discover(ctx, roots, DiscoveryOptions{}); e == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestDiscoverSkipsSidecarsAndReportsBrokenDatabase(t *testing.T) {
	dir := t.TempDir()
	roots := Roots{DB: filepath.Join(dir, "bad.db"), Claude: filepath.Join(dir, "claude"), Codex: filepath.Join(dir, "codex")}
	os.WriteFile(roots.DB, []byte("not sqlite"), 0600)
	path := filepath.Join(roots.Claude, "projects", "p", "subagents", "f7cc32fa-57aa-4888-9d36-5f4c92ddecfe.jsonl")
	os.MkdirAll(filepath.Dir(path), 0755)
	os.WriteFile(path, []byte("{}\n"), 0600)
	items, warnings, e := Discover(context.Background(), roots, DiscoveryOptions{})
	if e != nil || len(items) != 0 || len(warnings) != 1 {
		t.Fatal(items, warnings, e)
	}
}
