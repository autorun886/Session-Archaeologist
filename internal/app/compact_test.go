package app

import "testing"

func TestCompactNavigationPreservesEvidenceAndClarifiesOutcome(t *testing.T) {
	item := map[string]any{"id": "call", "source": map[string]any{"file": "long"}, "text": "original", "status": "completed", "unanswered_call_count": 3}
	m := map[string]any{"items": []any{item}}
	compactPayload(m, "calls")
	if item["source"] != nil || item["text"] != "original" || item["execution_outcome"] != "unknown" || item["calls_without_reply"] != 3 {
		t.Fatal(item)
	}
	raw := map[string]any{"items": []any{map[string]any{"source": "retained"}}}
	compactPayload(raw, "message")
	if raw["items"].([]any)[0].(map[string]any)["source"] != "retained" {
		t.Fatal(raw)
	}
}

func TestConversationDirectoryFlag(t *testing.T) {
	o, err := parse([]string{"conversation", "--directory", "-s", "ses_example"})
	if err != nil || !o.Directory {
		t.Fatal(o, err)
	}
}
