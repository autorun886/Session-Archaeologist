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

	"session-archaeologist/internal/cache"
)

func readerFixture(t *testing.T) (string, *sql.DB, string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`CREATE TABLE session_v2(id TEXT,title TEXT,directory TEXT,parent_id TEXT,fork_session_id TEXT,fork_boundary TEXT)`,
		`CREATE TABLE session_message(id TEXT PRIMARY KEY,session_id TEXT,type TEXT,seq INTEGER,time_created INTEGER,data TEXT)`,
		`CREATE INDEX session_seq ON session_message(session_id,seq)`,
		`CREATE TABLE session_part(message_id TEXT,session_id TEXT,ordinal INTEGER,data TEXT,PRIMARY KEY(message_id,ordinal))`,
		`INSERT INTO session_v2 VALUES('ses_a','A','D:/project',NULL,NULL,NULL),('ses_norm','normalized','D:/project',NULL,NULL,NULL)`,
	} {
		if _, e = db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	output := "DO_NOT_CACHE_OUTPUT_" + strings.Repeat("result-data-", 5000)
	script := "DO_NOT_CACHE_SCRIPT_" + strings.Repeat("script-data-", 5000)
	tool, _ := json.Marshal(map[string]any{"type": "tool", "id": "native-call", "name": "shell", "state": map[string]any{"status": "completed", "input": map[string]string{"command": "echo test", "script": script}, "content": []map[string]string{{"type": "text", "text": output}}, "metadata": map[string]any{"exit": 0, "truncated": false, "sessionID": "ses_norm"}}})
	last := strings.Repeat("完整回复🙂", 1000)
	for i, row := range [][3]string{{"u", "user", `{"text":"request","files":[{},{}]}`}, {"a", "assistant", `{"content":[` + string(tool) + `]}`}, {"reply", "assistant", `{"content":[{"type":"text","text":` + strconvQuoted(last) + `}]}`}, {"nu", "user", `{"text":"normalized request"}`}, {"na", "assistant", `{"content":[]}`}} {
		sid := "ses_a"
		if i >= 3 {
			sid = "ses_norm"
		}
		if _, e = db.Exec(`INSERT INTO session_message VALUES(?,?,?,?,?,?)`, row[0], sid, row[1], i, i, row[2]); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Exec(`INSERT INTO session_part VALUES('na','ses_norm',0,?),('na','ses_norm',1,'{"type":"text","text":"normalized reply"}')`, string(tool)); e != nil {
		t.Fatal(e)
	}
	return path, db, output, last
}
func strconvQuoted(s string) string { b, _ := json.Marshal(s); return string(b) }
func queryReader(t *testing.T, s *Store, ids []string, c *cache.Manager) *Reader {
	t.Helper()
	r, e := s.Begin(context.Background(), ids, c)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(r.Close)
	return r
}

func TestCompactCatalogueCacheAndLazyHydration(t *testing.T) {
	path, _, output, last := readerFixture(t)
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	cfg := cache.Defaults(filepath.Join(t.TempDir(), "cache"))
	manager, e := cache.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	r := queryReader(t, store, []string{"ses_a", "ses_norm"}, manager)
	ss, e := r.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	if r.Stats.DecodedMessages != 5 || ss[0].Conversation[1].TextDeferred != true || ss[0].Conversation[1].CallCount != 1 {
		t.Fatal("catalogue structure changed")
	}
	for _, s := range ss {
		for _, m := range s.Messages {
			if len(m.Raw) > 0 {
				t.Fatal("raw messages retained in catalogue")
			}
		}
		for _, c := range s.Calls {
			if len(c.Input) > 0 || len(c.Raw) > 0 {
				t.Fatal("tool payload retained in catalogue")
			}
		}
	}
	if ss[0].Coverage.Summary.UserAttachments != 2 || ss[0].Coverage.Summary.UnselectedRelatedSessions != 0 {
		t.Fatal("compact coverage lost attachments or selected relation")
	}
	r.Close()
	key := cache.Key("catalogue-v1:"+store.path, "ses_a")
	stamp, e := sourceStamp(path)
	if e != nil {
		t.Fatal(e)
	}
	encoded, ok := manager.Get(key, stamp)
	if !ok || bytes.Contains(encoded, []byte(output)) || bytes.Contains(encoded, []byte("DO_NOT_CACHE_SCRIPT_")) || bytes.Contains(encoded, []byte(last)) {
		t.Fatal("catalogue cache duplicated full history payloads")
	}
	manager2, e := cache.New(cfg)
	if e != nil {
		t.Fatal(e)
	}
	warm := queryReader(t, store, []string{"ses_a", "ses_norm"}, manager2)
	cached, e := warm.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	if warm.Stats.DecodedMessages != 0 || warm.Stats.SourceBytes != 0 || manager2.Stats().DiskHits != 2 {
		t.Fatalf("warm query reread source bodies: %+v %+v", warm.Stats, manager2.Stats())
	}
	page := []Entry{cached[0].Conversation[1]}
	if e = warm.HydrateEntries(page, cached[0].Calls, true); e != nil {
		t.Fatal(e)
	}
	if page[0].Text != last || page[0].TextDeferred || len(page[0].CallIDs) != 1 {
		t.Fatal("lazy conversation hydration lost original text or association")
	}
	call := cached[1].Calls[0]
	if e = warm.HydrateCall(&call, true); e != nil {
		t.Fatal(e)
	}
	if !bytes.Contains(call.Input, []byte("DO_NOT_CACHE_SCRIPT_")) || len(call.Raw) > 0 {
		t.Fatal("input hydration loaded output or lost input")
	}
	if e = warm.HydrateCall(&call, false); e != nil || call.OutputText() != output {
		t.Fatalf("normalized raw evidence changed: %v", e)
	}
}

func TestExactEvidenceReadsOnlyTargetAndSkipsMalformedUnrelatedHistory(t *testing.T) {
	path, db, output, _ := readerFixture(t)
	if _, e := db.Exec(`INSERT INTO session_message VALUES('broken','ses_a','assistant',100,100,'{bad json')`); e != nil {
		t.Fatal(e)
	}
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	cfg := cache.Defaults(filepath.Join(t.TempDir(), "cache"))
	manager, _ := cache.New(cfg)
	r := queryReader(t, store, []string{"ses_a"}, manager)
	ss, e := r.Selected("result", "", "a@0")
	if e != nil {
		t.Fatal(e)
	}
	if len(ss[0].Calls) != 1 || ss[0].Calls[0].OutputText() != output || r.Stats.DecodedMessages != 1 || ss[0].CoverageLoaded {
		t.Fatal("targeted read scanned unrelated history or asserted full inventory")
	}
	r.Close()
	if _, e = os.Stat(cfg.Dir); !os.IsNotExist(e) {
		t.Fatal("selected evidence created an unnecessary cache")
	}
}

func TestCacheInvalidationWithoutUpdatedTimestampAndStableSnapshot(t *testing.T) {
	path, db, _, last := readerFixture(t)
	if _, e := db.Exec(`PRAGMA journal_mode=WAL`); e != nil {
		t.Fatal(e)
	}
	store, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	cfg := cache.Defaults(filepath.Join(t.TempDir(), "cache"))
	manager, _ := cache.New(cfg)
	cold := queryReader(t, store, []string{"ses_a"}, manager)
	if _, e = cold.Catalogue(); e != nil {
		t.Fatal(e)
	}
	cold.Close()
	pinned := queryReader(t, store, []string{"ses_a"}, manager)
	updated := strings.Replace(last, "完整", "修改", 1)
	if _, e = db.Exec(`UPDATE session_message SET data=? WHERE id='reply'`, `{"content":[{"type":"text","text":`+strconvQuoted(updated)+`}]}`); e != nil {
		t.Fatal(e)
	}
	old, e := pinned.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	entries := []Entry{old[0].Conversation[1]}
	if e = pinned.HydrateEntries(entries, nil, false); e != nil {
		t.Fatal(e)
	}
	if entries[0].Text != last || !pinned.Stats.SnapshotChanged {
		t.Fatal("cache/body read crossed a concurrent commit")
	}
	pinned.Close()
	current := queryReader(t, store, []string{"ses_a"}, manager)
	ss, e := current.Catalogue()
	if e != nil {
		t.Fatal(e)
	}
	entries = []Entry{ss[0].Conversation[1]}
	if e = current.HydrateEntries(entries, nil, false); e != nil {
		t.Fatal(e)
	}
	if entries[0].Text != updated || current.Stats.DecodedMessages == 0 {
		t.Fatal("same-size update with no time_updated column served stale cache")
	}
	current.Close()
	status, e := manager.Status()
	if e != nil || status.Entries != 1 {
		t.Fatal("invalidated generations accumulated")
	}
}

func TestStampDetectsSameSizeSQLUpdateWithPreservedMtime(t *testing.T) {
	path, db, _, _ := readerFixture(t)
	before, e := sourceStamp(path)
	if e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`UPDATE session_v2 SET title='B' WHERE id='ses_a'`); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(path, info.ModTime(), info.ModTime()); e != nil {
		t.Fatal(e)
	}
	after, e := sourceStamp(path)
	if e != nil {
		t.Fatal(e)
	}
	if after == before {
		t.Fatal("SQLite commit header changes missed when size and mtime were unchanged")
	}
}
