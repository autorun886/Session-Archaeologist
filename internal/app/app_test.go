package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"session-archaeologist/internal/cache"
	"session-archaeologist/internal/history"
)

func TestMultiSessionInput(t *testing.T) {
	for _, args := range [][]string{
		{"conversation", "opencode", "-s", "ses_a", "opencode", "-s", "ses_b"},
		{"conversation", "opencode -s ses_a", "opencode -s ses_b"},
		{"-s", "ses_a,ses_b", "conversation", "--session=ses_a"},
	} {
		o, err := parse(args)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(o.Sessions, []string{"ses_a", "ses_b"}) {
			t.Fatalf("sessions: %v", o.Sessions)
		}
	}
	for _, args := range [][]string{{"conversation", "--limit", "-1"}, {"conversation", "-s"}, {"conversation", "--bogus=x"}} {
		if _, err := parse(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestInvestigationWorkflow(t *testing.T) {
	t.Setenv("SA_CACHE_DIR", filepath.Join(t.TempDir(), "cache"))
	path := filepath.Join(t.TempDir(), "evidence.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE session_v2(id TEXT,title TEXT,directory TEXT,parent_id TEXT,fork_session_id TEXT,fork_boundary TEXT)`,
		`CREATE TABLE session_message(id TEXT,session_id TEXT,type TEXT,seq INTEGER,time_created INTEGER,data TEXT)`,
		`INSERT INTO session_v2 VALUES('ses_a','test','D:/项目',NULL,NULL,NULL)`,
	} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	old := `{"content":[{"type":"tool","id":"old-call","name":"shell","state":{"status":"completed","input":{"command":"old command"},"content":[{"type":"text","text":"bootstrap failed"}],"metadata":{"exit":1,"truncated":false}}}]}`
	current := `{"content":[{"type":"text","text":"starting"},{"type":"tool","id":"new-call","name":"shell","state":{"status":"completed","input":{"command":"echo input-only-keyword","path":"D:\\项目\\file","script":"` + strings.Repeat("large body ", 100) + `"},"content":[{"type":"text","text":"甲乙🙂\nresult only"},{"type":"image","data":"image bytes"}],"metadata":{"exit":0,"truncated":true}}},{"type":"text","text":"finished"}]}`
	for i, row := range [][3]string{{"u0", "user", `{"text":"first request"}`}, {"a0", "assistant", old}, {"u1", "user", `{"text":"new request"}`}, {"a1", "assistant", current}} {
		if _, err = db.Exec(`INSERT INTO session_message VALUES(?,'ses_a',?,?,?,?)`, row[0], row[1], i, i, row[2]); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	invoke := func(args ...string) map[string]json.RawMessage {
		t.Helper()
		args = append(args, "--db", path, "-s", "ses_a")
		var b bytes.Buffer
		if err := run(context.Background(), args, &b); err != nil {
			t.Fatal(err)
		}
		var v map[string]json.RawMessage
		if json.Unmarshal(b.Bytes(), &v) != nil {
			t.Fatal("invalid CLI JSON")
		}
		return v
	}
	conversation := invoke("conversation")
	var entries []history.Entry
	_ = json.Unmarshal(conversation["items"], &entries)
	if len(entries) != 4 || len(entries[3].CallIDs) != 0 || entries[3].CallCount != 1 {
		t.Fatalf("bad concise dialogue: %+v", entries)
	}
	if *entries[0].TurnCallCount != 1 || *entries[0].UnansweredCallCount != 1 {
		t.Fatal("interrupted request's calls disappeared")
	}
	withIDs := invoke("conversation", "--call-ids")
	_ = json.Unmarshal(withIDs["items"], &entries)
	if len(entries[3].CallIDs) != 1 {
		t.Fatal("call ID opt-in did not work")
	}
	listing := invoke("calls", "--user", "u0")
	var calls []callListing
	_ = json.Unmarshal(listing["items"], &calls)
	if len(calls) != 1 || calls[0].ReplyID != "" || calls[0].ExitCode == nil || *calls[0].ExitCode != 1 {
		t.Fatalf("wrong unanswered execution: %+v", calls)
	}
	listing = invoke("calls", "--reply", "a1@2")
	_ = json.Unmarshal(listing["items"], &calls)
	if len(calls) != 1 || len(calls[0].Input) != 0 || !strings.Contains(calls[0].InputPreview, "echo") || calls[0].ResultTruncated == nil || !*calls[0].ResultTruncated {
		t.Fatalf("bad call preview: %+v", calls)
	}
	full := invoke("calls", "--reply", "a1@2", "--full-input")
	_ = json.Unmarshal(full["items"], &calls)
	if len(calls[0].Input) < 1000 || !calls[0].InputIncluded {
		t.Fatal("full input not recoverable")
	}
	for _, args := range [][]string{
		{"search", "--reply", "a1@2", "--in", "output", "--query", "input-only-keyword"},
		{"search", "--reply", "a1@2", "--in", "output", "--query", "bootstrap"},
	} {
		v := invoke(args...)
		if string(v["total"]) != "0" {
			t.Fatalf("scope/input noise leaked: %s", v["total"])
		}
	}
	hits := invoke("search", "--reply", "a1@2", "--in", "output", "--query", "result", "--path", `D:\项目`)
	if string(hits["total"]) != "1" {
		t.Fatal("output/path combination failed")
	}
	hits = invoke("search", "--user", "u0", "--in", "output", "--query", "failed")
	if string(hits["total"]) != "1" {
		t.Fatal("interrupted request not searchable")
	}
	out := invoke("result", "--call", "new-call", "--view", "output", "--length", "3")
	var text string
	_ = json.Unmarshal(out["text"], &text)
	if text != "甲乙🙂" || string(out["next_start"]) != "3" || string(out["has_nontext_content"]) != "true" {
		t.Fatalf("bad decoded output: %+v", out)
	}
	raw := invoke("result", "--call", "new-call")
	if !bytes.Contains(raw["raw"], []byte("image bytes")) {
		t.Fatal("raw mode dropped non-text results")
	}
	input := invoke("result", "--call", "new-call", "--view", "input")
	if !bytes.Contains(input["raw"], []byte("large body")) {
		t.Fatal("input view lost full script")
	}
	counts := invoke("overview", "--user", "u0")
	var summaries []history.Overview
	_ = json.Unmarshal(counts["items"], &summaries)
	if len(summaries) != 1 || summaries[0].Calls != 1 || summaries[0].NonzeroExits != 1 || summaries[0].ToolErrors != 0 || summaries[0].StartSeq != 0 {
		t.Fatalf("overview conflated completion with success: %+v", summaries)
	}
	coverage := invoke("coverage")
	var inventory []history.CoverageSummary
	_ = json.Unmarshal(coverage["summaries"], &inventory)
	if len(inventory) != 1 || inventory[0].TruncatedResults != 1 || inventory[0].NonTextBlocks != 1 {
		t.Fatal("coverage lost source boundaries")
	}
	window := invoke("context", "--at", "new-call", "--before", "1", "--after", "1")
	var events []history.Event
	_ = json.Unmarshal(window["items"], &events)
	if len(events) != 3 || events[0].ID != "a1@0" || events[1].ID != "a1@1" || events[2].ID != "a1@2" {
		t.Fatalf("wrong context order: %+v", events)
	}
	failures := invoke("calls", "--all", "--failed")
	_ = json.Unmarshal(failures["items"], &calls)
	if len(calls) != 1 || calls[0].NativeID != "old-call" {
		t.Fatal("completed nonzero exit missing from failure navigation")
	}
	hits = invoke("search", "--reply", "a1@2", "--in", "output", "--query", "甲|result", "--regex", "--matches", "1")
	var matches []hit
	_ = json.Unmarshal(hits["items"], &matches)
	if len(matches) != 1 || matches[0].MatchCount != 2 || len(matches[0].Matches) != 1 || matches[0].MoreMatches == nil {
		t.Fatal("multiple occurrences were hidden")
	}
	nextHits := invoke(matches[0].MoreMatches.Args...)
	_ = json.Unmarshal(nextHits["items"], &matches)
	if len(matches) != 1 || matches[0].Matches[0].Index != 1 || matches[0].Matches[0].Start != 4 {
		t.Fatalf("wrong Unicode match location: %+v", matches)
	}
	read := invoke(matches[0].Matches[0].Read.Args...)
	_ = json.Unmarshal(read["text"], &text)
	if !strings.Contains(text, "result only") {
		t.Fatal("search read action did not locate matching output")
	}
	inputHits := invoke("search", "--call", "new-call", "--in", "input", "--query", `D:\项目`)
	_ = json.Unmarshal(inputHits["items"], &matches)
	read = invoke(matches[0].Matches[0].Read.Args...)
	_ = json.Unmarshal(read["text"], &text)
	if !strings.Contains(text, `D:\项目`) {
		t.Fatal("input search offsets diverged from readable view")
	}
}

func TestScopeErrorsAndFlagValidation(t *testing.T) {
	ss := []history.Session{{ID: "ses_a", Conversation: []history.Entry{{ID: "reply@0", MessageID: "reply", Role: "assistant"}, {ID: "reply@1", MessageID: "reply", Role: "assistant"}}}}
	if _, err := history.ResolveScope(ss, "reply", ""); err == nil {
		t.Fatal("ambiguous message accepted")
	}
	if _, err := history.ResolveScope(ss, "missing", ""); err == nil {
		t.Fatal("missing reply accepted")
	}
	if scope, err := history.ResolveScope(ss, "reply@0", ""); err != nil || scope.Contains(history.Call{SessionID: "ses_other", ReplyID: "reply@0"}) {
		t.Fatal("scope crosses sessions")
	}
	for _, args := range [][]string{
		{"search", "--in", "unknown"}, {"result", "--view", "unknown"}, {"conversation", "--in", "output"}, {"search", "--reply", "r", "--user", "u"}, {"search", "--type", "user", "--in", "output"}, {"message", "--reply", "r"},
		{"conversation", "--budget", "10"}, {"search", "--matches", "0"}, {"search", "--match-offset", "3"}, {"overview", "--item-start", "1"}, {"overview", "--response-start", "3"},
		{"conversation", "--cache", "unknown"}, {"cache", "delete-everything"}, {"conversation", "--cache-max-mb", "0"}, {"conversation", "--cache-entry-mb", "0"},
	} {
		if _, err := parse(args); err == nil {
			t.Fatalf("invalid option combination accepted: %v", args)
		}
	}
}

func TestCacheManagementDoesNotRequireSourceAndPreservesPolicy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cache")
	t.Setenv("SA_CACHE_DIR", dir)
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
	m := invoke("cache", "status", "--db", filepath.Join(t.TempDir(), "missing.db"))
	if string(m["initialized"]) != "false" {
		t.Fatal("cache status created a cache directory or needed source data")
	}
	if _, e := os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("status wrote cache files")
	}
	manager, e := cache.New(cache.Defaults(dir))
	if e != nil {
		t.Fatal(e)
	}
	if !manager.Put(cache.Key("test", "session"), "v", []byte("metadata")) {
		t.Fatal(manager.Stats())
	}
	m = invoke("cache", "status")
	if string(m["entries"]) != "1" {
		t.Fatal("cache status omitted entry")
	}
	m = invoke("cache", "clear")
	if string(m["entries"]) != "0" {
		t.Fatal("cache clear did not reclaim entries")
	}
	o, e := parse([]string{"search", "-s", "ses_a", "--query", "test", "--cache", "off", "--cache-max-mb", "64", "--cache-dir", dir})
	if e != nil {
		t.Fatal(e)
	}
	a := readAction(o, "ses_a", "a@0", "output", 0, "", true)
	next, e := parse(a.Args)
	if e != nil || next.CacheMode != "off" || next.CacheMaxMB != 64 || next.CacheDir != dir {
		t.Fatal("generated read action lost cache settings")
	}
}

func TestPaginationAndUnicodeEvidence(t *testing.T) {
	p := paginate([]int{1, 2, 3}, 0, 2)
	if p.Next == nil || *p.Next != 2 || p.Total != 3 {
		t.Fatalf("bad page: %+v", p)
	}
	if p := paginate([]int{1}, 20, 2); len(p.Items) != 0 || p.Next != nil {
		t.Fatalf("bad empty page: %+v", p)
	}
	raw := json.RawMessage(`{"text":"甲乙🙂丙"}`)
	e := evidence("s", "m", history.Source{}, raw, options{Start: 9, Length: 2})
	if e.RawText != "甲乙" || e.Next == nil {
		t.Fatalf("Unicode slice corrupted: %+v", e)
	}
	if e := evidence("s", "m", history.Source{}, raw, options{}); string(e.Raw) != string(raw) {
		t.Fatal("default raw result truncated")
	}
}

func TestSearchDecodedPathsAndRegex(t *testing.T) {
	sessions := []history.Session{{ID: "ses_a", Messages: []history.Message{{ID: "m", Type: "assistant", Raw: json.RawMessage(`{"command":"type D:\\项目\\FILE.txt","output":"完整结果"}`)}}}}
	for _, o := range []options{
		{Query: `D:\项目\file.txt`},
		{Query: `完整.*`, Regex: true},
		{Query: "结果", Path: `D:\项目`},
	} {
		v, err := search(sessions, o)
		if err != nil {
			t.Fatal(err)
		}
		if v.(page[hit]).Total != 1 {
			t.Fatalf("query did not match: %+v", o)
		}
	}
	v, err := search(sessions, options{Query: "file.txt", CaseSensitive: true})
	if err != nil || v.(page[hit]).Total != 0 {
		t.Fatal("case sensitivity ignored")
	}
	if _, err = search(sessions, options{Query: "[", Regex: true}); err == nil {
		t.Fatal("invalid regex accepted")
	}
}

func TestSearchRepeatedMatchesRetainsBoundedPrefix(t *testing.T) {
	raw, _ := json.Marshal(map[string]string{"output": strings.Repeat("x", 20000)})
	sessions := []history.Session{{ID: "ses_a", Messages: []history.Message{{ID: "m", Type: "assistant", Raw: raw}}}}
	v, e := search(sessions, options{Query: "x", Limit: 1})
	if e != nil {
		t.Fatal(e)
	}
	hits := v.(page[hit])
	if hits.Total != 1 || len(hits.Items) != 1 || !hits.Items[0].MatchCountLowerBound || hits.Items[0].MatchCount != 4097 || len(hits.Items[0].Matches) != 3 {
		t.Fatal("high match density allocated or reported a full match set")
	}
}
