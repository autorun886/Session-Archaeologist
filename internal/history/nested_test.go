package history

import (
	"encoding/json"
	"testing"
)

func TestNestedFailuresPreserveWrapperStatus(t *testing.T) {
	raw := json.RawMessage(`{"content":[{"type":"tool","name":"execute","state":{"status":"completed","input":{},"metadata":{"toolCalls":[{"status":"error"},{"status":"failed"},{"status":"completed"}]}}}]}`)
	s := Session{ID: "ses_nested", Messages: []Message{{ID: "m", Type: "assistant", Raw: raw}}}
	if err := assemble(&s, nil); err != nil {
		t.Fatal(err)
	}
	if len(s.Calls) != 1 {
		t.Fatalf("calls: %d", len(s.Calls))
	}
	c := s.Calls[0]
	if c.Status != "completed" || c.NestedToolErrors != 2 || !c.Failed() {
		t.Fatalf("unexpected classification: %+v", c)
	}
	c.NestedToolErrors = 0
	if c.Failed() {
		t.Fatal("successful wrapper classified as failed")
	}
}
