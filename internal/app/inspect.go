package app

import (
	"encoding/json"
	"strings"

	"session-archaeologist/internal/history"
)

type callListing struct {
	history.Call
	InputPreview     string `json:"input_preview,omitempty"`
	InputCharacters  int    `json:"input_characters"`
	InputIncluded    bool   `json:"input_included"`
	PreviewTruncated bool   `json:"preview_truncated"`
}

func listCall(c history.Call, full bool) callListing {
	v := callListing{Call: c, InputCharacters: len([]rune(string(c.Input)))}
	if len(c.Input) == 0 {
		v.InputCharacters = c.InputCharacters
		v.InputPreview = c.InputPreview
	}
	v.Call.InputPreview = ""
	v.Call.InputCharacters = 0
	v.Call.StoredFiles = nil
	v.Call.Inventory = nil
	if full {
		v.InputIncluded = true
		return v
	}
	if len(c.Input) == 0 {
		v.Call.Input = nil
		r := []rune(v.InputPreview)
		v.PreviewTruncated = len(r) > 240
		v.InputPreview = string(r[:min(240, len(r))])
		return v
	}
	// Prefer the action over JSON keys and large inline file/script payloads.
	var input map[string]json.RawMessage
	text := string(c.Input)
	if json.Unmarshal(c.Input, &input) == nil {
		for _, key := range []string{"command", "path", "filePath", "pattern", "query", "description"} {
			var value string
			if raw, ok := input[key]; ok && json.Unmarshal(raw, &value) == nil && value != "" {
				text = key + ": " + value
				break
			}
		}
	}
	r := []rune(text)
	v.InputPreview = string(r[:min(240, len(r))])
	// A preview is deliberately not the complete structured input, even when its
	// preferred command/path happens to be short. Full recovery is always possible.
	v.PreviewTruncated = len(r) > 240
	v.Call.Input = nil
	return v
}

type outputEvidence struct {
	SessionID         string          `json:"session_id"`
	ID                string          `json:"id"`
	Source            history.Source  `json:"source"`
	View              string          `json:"view"`
	Status            string          `json:"status"`
	Text              string          `json:"text"`
	Metadata          json.RawMessage `json:"metadata,omitempty"`
	HasNonTextContent bool            `json:"has_nontext_content"`
	Start             int             `json:"start"`
	Total             int             `json:"total_characters"`
	Next              *int            `json:"next_start"`
	SHA256            string          `json:"sha256"`
	Partial           bool            `json:"partial"`
}

func outputView(c history.Call, o options) outputEvidence {
	var state struct {
		Metadata json.RawMessage `json:"metadata"`
		Content  []struct {
			Type string `json:"type"`
		} `json:"content"`
	}
	_ = json.Unmarshal(c.Output(), &state)
	v := textView(c.SessionID, c.ID, c.Source, c.OutputText(), "output_text", o)
	v.Status = c.Status
	v.Metadata = state.Metadata
	for _, b := range state.Content {
		if b.Type != "text" {
			v.HasNonTextContent = true
		}
	}
	return v
}

func textView(sid, id string, source history.Source, text, view string, o options) outputEvidence {
	fragment, total, end := textRange(text, o.Start, viewLength(o))
	start := min(o.Start, total)
	v := outputEvidence{SessionID: sid, ID: id, Source: source, View: view, Text: fragment, Start: start, Total: total, SHA256: hashText(text), Partial: start > 0 || end < total}
	if end < total {
		n := end
		v.Next = &n
	}
	return v
}

func toolSearch(o options) bool {
	return o.Tool != "" || o.Type == "tool" || o.In != "" || o.Reply != "" || o.User != "" || o.Status != "" || o.Failed || o.Call != ""
}

// containsPath filters on the whole record even when the match itself is
// restricted to output, so commands can be narrowed by their input file path.
func containsPath(raw json.RawMessage, path string) bool {
	return path == "" || strings.Contains(unescape(raw), path)
}
