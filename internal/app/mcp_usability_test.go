package app

import (
	"bytes"
	"encoding/json"
	"github.com/google/jsonschema-go/jsonschema"
	"strings"
	"testing"
)

func TestCallsScopeSchema(t *testing.T) {
	b, _ := json.Marshal(mcpInputSchema("calls"))
	var schema jsonschema.Schema
	if err := json.Unmarshal(b, &schema); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		raw   string
		valid bool
	}{{`{}`, false}, {`{"all":false}`, false}, {`{"reply":""}`, false}, {`{"all":true}`, true}, {`{"user":"u"}`, true}, {`{"reply":"r"}`, true}} {
		var input any
		json.Unmarshal([]byte(tc.raw), &input)
		if err := resolved.Validate(input); (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.raw, err)
		}
	}
}

func TestMCPHugeMetadataKeepsStructuredContinuation(t *testing.T) {
	var buf bytes.Buffer
	o := options{Command: "overview", MCP: true, Compact: true, Budget: 2048, Limit: 50}
	if err := writeResponse(&buf, map[string]any{"items": []any{map[string]any{"huge": strings.Repeat("x", 10000)}}, "total": 1}, o, nil); err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(buf.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["format"] == "json_fragment" || result["continuation"] == nil {
		t.Fatal(result)
	}
	next := result["continuation"].(map[string]any)
	if next["tool"] != "sa_overview" || next["arguments"].(map[string]any)["budget"].(float64) <= 2048 {
		t.Fatal(next)
	}
}
