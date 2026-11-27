package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"session-archaeologist/internal/history"
)

func renderForTest(t *testing.T, payload any, o options) map[string]json.RawMessage {
	t.Helper()
	var b bytes.Buffer
	if e := writeResponse(&b, payload, o, nil); e != nil {
		t.Fatal(e)
	}
	n := len([]rune(b.String()))
	if o.Budget > 0 && n > o.Budget {
		t.Fatalf("budget exceeded: %d > %d", n, o.Budget)
	}
	var m map[string]json.RawMessage
	if e := json.Unmarshal(b.Bytes(), &m); e != nil {
		t.Fatal(e)
	}
	var budget struct {
		Used int `json:"used_characters"`
	}
	_ = json.Unmarshal(m["budget"], &budget)
	if budget.Used != n {
		t.Fatalf("wrong measured size: %d != %d", budget.Used, n)
	}
	return m
}

func resumeForTest(t *testing.T, m map[string]json.RawMessage) (options, bool) {
	t.Helper()
	raw, ok := m["continuation"]
	if !ok {
		return options{}, false
	}
	var a Action
	if e := json.Unmarshal(raw, &a); e != nil {
		t.Fatal(e)
	}
	o, e := parse(a.Args)
	if e != nil {
		t.Fatalf("invalid emitted continuation %v: %v", a.Args, e)
	}
	return o, true
}

func TestBudgetedEvidenceLosslessAndGuarded(t *testing.T) {
	raw := json.RawMessage("{\n  \"text\": " + strconvQuote(strings.Repeat("甲🙂\n\"", 1200)) + "\n}")
	o := options{Command: "result", Call: "call", Sessions: []string{"ses_a"}, Budget: 3000, Limit: 50}
	var recovered strings.Builder
	pages := 0
	for {
		pages++
		if pages > 100 {
			t.Fatal("non-progressing continuation")
		}
		e := evidence("ses_a", "call", history.Source{}, raw, o)
		m := renderForTest(t, e, o)
		if _, fragment := m["format"]; fragment {
			t.Fatal("ordinary raw evidence fell back to generic fragments")
		}
		var text string
		if e := json.Unmarshal(m["raw_text"], &text); e != nil {
			t.Fatalf("expected raw slice: %v", e)
		}
		recovered.WriteString(text)
		var more bool
		o, more = resumeForTest(t, m)
		if !more {
			break
		}
	}
	if recovered.String() != string(raw) || pages < 2 {
		t.Fatal("raw JSON changed, skipped or duplicated while paging")
	}
	o = options{Command: "result", Call: "call", Sessions: []string{"ses_a"}, Budget: 3000, ExpectHash: "wrong"}
	if e := writeResponse(&bytes.Buffer{}, evidence("ses_a", "call", history.Source{}, raw, o), o, nil); !errors.Is(e, errEvidenceChanged) {
		t.Fatalf("changed content accepted: %v", e)
	}
}

func strconvQuote(text string) string { b, _ := json.Marshal(text); return string(b) }

func TestConversationBudgetResumesInsideItemWithoutSkipping(t *testing.T) {
	long := strings.Repeat("很长的回复🙂\n", 1000)
	entries := []history.Entry{{ID: "a@0", SessionID: "ses_a", Role: "assistant", Text: long}, {ID: "u", SessionID: "ses_a", Role: "user", Text: "next request"}}
	o := options{Command: "conversation", Sessions: []string{"ses_a"}, Budget: 3000, Limit: 50}
	recovered := map[string]string{}
	pages := 0
	for {
		pages++
		if pages > 100 {
			t.Fatal("non-progressing dialogue cursor")
		}
		m := renderForTest(t, paginate(entries, o.Offset, o.Limit), o)
		if _, fragment := m["format"]; fragment {
			t.Fatal("conversation text fell back to generic fragments")
		}
		var items []struct{ ID, Text string }
		_ = json.Unmarshal(m["items"], &items)
		for _, item := range items {
			recovered[item.ID] += item.Text
		}
		var more bool
		o, more = resumeForTest(t, m)
		if !more {
			break
		}
	}
	if recovered["a@0"] != long || recovered["u"] != "next request" || pages < 2 {
		t.Fatal("conversation cursor skipped or duplicated text")
	}
}

func TestOversizedStructuredResponseFragmentAndMutation(t *testing.T) {
	payload := map[string]any{"metadata": map[string]string{"unusual": strings.Repeat("巨大元数据\n", 1500)}}
	o := options{Command: "overview", Sessions: []string{"ses_a"}, Budget: 2500, Limit: 50}
	var recovered strings.Builder
	pages := 0
	var firstResume options
	for {
		pages++
		if pages > 100 {
			t.Fatal("fragment cursor did not progress")
		}
		m := renderForTest(t, payload, o)
		var format, text string
		_ = json.Unmarshal(m["format"], &format)
		_ = json.Unmarshal(m["text"], &text)
		if format != "json_fragment" {
			t.Fatal("fallback not marked")
		}
		recovered.WriteString(text)
		var more bool
		o, more = resumeForTest(t, m)
		if pages == 1 {
			firstResume = o
		}
		if !more {
			break
		}
	}
	var decoded map[string]any
	if e := json.Unmarshal([]byte(recovered.String()), &decoded); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(decoded["metadata"], map[string]any{"unusual": payload["metadata"].(map[string]string)["unusual"]}) {
		t.Fatal("structured metadata changed")
	}
	payload["metadata"] = "changed"
	if e := writeResponse(&bytes.Buffer{}, payload, firstResume, nil); !errors.Is(e, errEvidenceChanged) {
		t.Fatalf("changed fragment response accepted: %v", e)
	}
}

func TestUnlimitedAndFullInputBudgetDisclosure(t *testing.T) {
	input := json.RawMessage(`{"command":"echo ok","script":"` + strings.Repeat("x", 10000) + `"}`)
	items := []callListing{listCall(history.Call{ID: "call", SessionID: "ses_a", Input: input}, true)}
	o := options{Command: "calls", All: true, Sessions: []string{"ses_a"}, Limit: 50, Budget: 5000}
	m := renderForTest(t, paginate(items, 0, 50), o)
	var rows []map[string]json.RawMessage
	_ = json.Unmarshal(m["items"], &rows)
	if len(rows) != 1 || string(rows[0]["input_omitted_due_to_budget"]) != "true" || len(rows[0]["read_input"]) == 0 {
		t.Fatal("full input was silently omitted")
	}
	o.Budget = 0
	m = renderForTest(t, paginate(items, 0, 50), o)
	_ = json.Unmarshal(m["items"], &rows)
	if len(rows[0]["input"]) < 10000 {
		t.Fatal("unlimited output lost full input")
	}
}
