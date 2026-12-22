package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"session-archaeologist/internal/history"
)

const schemaVersion = "0.2"

var errEvidenceChanged = errors.New("evidence changed; restart the read")

func encodeJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return b.Bytes(), err
}
func intValue(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case json.Number:
		i, _ := strconv.Atoi(string(n))
		return i
	case float64:
		return int(n)
	}
	return 0
}
func cloneMap(m map[string]any) map[string]any {
	n := make(map[string]any, len(m))
	for k, v := range m {
		n[k] = v
	}
	return n
}

func measured(m map[string]any) ([]byte, error) {
	if _, ok := m["total_characters"]; ok {
		value, found := m["text"].(string)
		if !found {
			value, found = m["raw_text"].(string)
		}
		if found {
			read := len([]rune(value))
			remaining := max(0, intValue(m["total_characters"])-intValue(m["start"])-read)
			m["read_progress"] = map[string]any{"returned_characters": read, "remaining_characters": remaining, "end_reached": remaining == 0}
		}
	}
	budget, _ := m["budget"].(map[string]any)
	for i := 0; i < 5; i++ {
		b, e := encodeJSON(m)
		if e != nil {
			return nil, e
		}
		n := len([]rune(string(b)))
		if budget == nil || intValue(budget["used_characters"]) == n {
			return b, nil
		}
		budget["used_characters"] = n
	}
	return encodeJSON(m)
}
func writeMeasured(w io.Writer, m map[string]any) error {
	b, e := measured(m)
	if e != nil {
		return e
	}
	n, e := w.Write(b)
	if e == nil && n != len(b) {
		e = io.ErrShortWrite
	}
	return e
}

func writeResponse(w io.Writer, payload any, o options, sessions []history.Session) error {
	encoded, err := encodeJSON(payload)
	if err != nil {
		return err
	}
	var m map[string]any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err = decoder.Decode(&m); err != nil {
		return err
	}
	if o.ExpectHash != "" && m["sha256"] != o.ExpectHash {
		return errEvidenceChanged
	}
	m["schema_version"] = schemaVersion
	if o.Compact {
		compactPayload(m, o.Command)
		issues := map[string]int{}
		for _, s := range sessions {
			if !s.CoverageLoaded {
				continue
			}
			c := s.Coverage.Summary
			issues["related_sessions"] += c.UnselectedRelatedSessions
			issues["truncated_results"] += c.TruncatedResults
			issues["external_outputs"] += c.ExternalOutputs
			issues["blob_references"] += c.BlobReferences
		}
		for k, v := range issues {
			if v == 0 {
				delete(issues, k)
			}
		}
		if len(issues) > 0 {
			m["source_limits"] = issues
		}
	}
	if !o.Compact && o.Command != "coverage" && o.Command != "cache" && o.Command != "discover" {
		linked, truncated, external, blobs := 0, 0, 0, 0
		evaluated := len(sessions) > 0
		for _, s := range sessions {
			if !s.CoverageLoaded {
				evaluated = false
			}
			c := s.Coverage.Summary
			linked += c.UnselectedRelatedSessions
			truncated += c.TruncatedResults
			external += c.ExternalOutputs
			blobs += c.BlobReferences
		}
		co := options{Command: "coverage", DB: o.DB, Sessions: o.Sessions, Limit: 50, Budget: o.Budget}
		hint := map[string]any{"historical_completeness": "unknown", "read_tracking": "not_tracked", "counts_evaluated": evaluated, "inspect": action(withCache(o, co), "inspect source boundaries")}
		if evaluated {
			hint["unselected_related_sessions"] = linked
			hint["source_truncated_results"] = truncated
			hint["unopened_external_outputs"] = external
			hint["unopened_blob_references"] = blobs
		}
		m["coverage"] = hint
	}
	items, isList := m["items"].([]any)
	var originalText string
	if isList && len(items) > 0 {
		if first, ok := items[0].(map[string]any); ok {
			originalText, _ = first["text"].(string)
		}
	}
	if o.ItemStart > 0 {
		if !isList || len(items) == 0 {
			return fmt.Errorf("no conversation item at offset %d", o.Offset)
		}
		applyText(items[0].(map[string]any), originalText, o.ItemStart, len([]rune(originalText)))
	}
	if o.ItemHash != "" && hashText(originalText) != o.ItemHash {
		return errEvidenceChanged
	}
	// Include any explicitly requested item text range in the fragment domain,
	// but keep budget/continuation metadata outside that stable representation.
	fullPayload, err := encodeJSON(m)
	if err != nil {
		return err
	}
	if o.ResponseStart > 0 || o.ResponseHash != "" {
		return responseFragment(w, fullPayload, o)
	}
	m["budget"] = map[string]any{"limit_characters": o.Budget, "used_characters": 0, "truncated": false}
	setContinuation(m, o)
	fits := func(v map[string]any) bool {
		b, e := measured(v)
		return e == nil && (o.Budget == 0 || len([]rune(string(b))) <= o.Budget)
	}
	if fits(m) {
		return writeMeasured(w, m)
	}
	m["budget"].(map[string]any)["truncated"] = true
	if isList && len(items) > 0 {
		// Keep whole records where possible. A smaller list page always retains a
		// continuation for the first record not emitted.
		candidate := func(n int) map[string]any {
			v := cloneMap(m)
			v["items"] = items[:n]
			if n < len(items) {
				v["next_offset"] = o.Offset + n
			}
			setContinuation(v, o)
			return v
		}
		lo, hi := 1, len(items)
		best := 0
		for lo <= hi {
			mid := lo + (hi-lo)/2
			if fits(candidate(mid)) {
				best = mid
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		if best > 0 {
			return writeMeasured(w, candidate(best))
		}
		first, ok := items[0].(map[string]any)
		if ok {
			// Opted-in arrays or full input can exceed even a single-item page.
			// Point to the complete evidence explicitly rather than dropping silently.
			if _, ok := first["input"]; ok {
				delete(first, "input")
				first["input_included"] = false
				first["input_omitted_due_to_budget"] = true
				first["read_input"] = readAction(o, fmt.Sprint(first["session_id"]), fmt.Sprint(first["id"]), "input", 0, "", true)
			}
			if _, ok := first["call_ids"]; ok {
				delete(first, "call_ids")
				first["call_ids_omitted_due_to_budget"] = true
				n := options{Command: "calls", DB: o.DB, Sessions: []string{fmt.Sprint(first["session_id"])}, Reply: fmt.Sprint(first["id"]), Budget: o.Budget, Limit: 50}
				first["read_calls"] = action(withCache(o, n), "read calls separately")
			}
			if fits(candidate(1)) {
				return writeMeasured(w, candidate(1))
			}
			if o.Command == "conversation" && originalText != "" {
				r := []rune(originalText)
				start := min(o.ItemStart, len(r))
				lo, hi = start+1, len(r)
				best = start
				textCandidate := func(end int) map[string]any {
					applyText(first, originalText, start, end)
					v := candidate(1)
					if end < len(r) {
						v["next_offset"] = o.Offset
						n := o
						n.ItemStart = end
						n.ItemHash = hashText(originalText)
						v["continuation"] = action(n, "continue text in the same conversation item")
					}
					return v
				}
				for lo <= hi {
					mid := lo + (hi-lo)/2
					if fits(textCandidate(mid)) {
						best = mid
						lo = mid + 1
					} else {
						hi = mid - 1
					}
				}
				if best > start {
					return writeMeasured(w, textCandidate(best))
				}
			}
		}
	}
	if _, ok := m["total_characters"]; ok && !isList {
		text, key := "", "text"
		switch v := payload.(type) {
		case rawEvidence:
			key = "raw_text"
			if len(v.Raw) > 0 {
				text = string(v.Raw)
			} else {
				text = v.RawText
			}
			delete(m, "raw")
		case outputEvidence:
			text = v.Text
		}
		if text != "" {
			r := []rune(text)
			start := intValue(m["start"])
			total := intValue(m["total_characters"])
			candidate := func(n int) map[string]any {
				v := cloneMap(m)
				v[key] = string(r[:n])
				v["partial"] = start > 0 || start+n < total
				v["next_start"] = nil
				if start+n < total {
					v["next_start"] = start + n
				}
				setContinuation(v, o)
				return v
			}
			lo, hi, best := 1, len(r), 0
			for lo <= hi {
				mid := lo + (hi-lo)/2
				if fits(candidate(mid)) {
					best = mid
					lo = mid + 1
				} else {
					hi = mid - 1
				}
			}
			if best > 0 {
				return writeMeasured(w, candidate(best))
			}
		}
	}
	if o.MCP {
		// Keep the response structured even when one metadata record exceeds the budget.
		next := o
		next.Budget = max(32768, len([]rune(string(fullPayload)))*2+8192)
		result := map[string]any{"schema_version": schemaVersion, "items": []any{}, "budget": map[string]any{"limit_characters": o.Budget, "used_characters": 0, "truncated": true}, "notice": "Record exceeds budget; follow continuation to read it as structured JSON.", "continuation": action(next, "retry with enough room for the complete record")}
		return writeMeasured(w, result)
	}
	return responseFragment(w, fullPayload, o)
}

func applyText(item map[string]any, text string, start, end int) {
	r := []rune(text)
	start = min(start, len(r))
	end = min(end, len(r))
	item["text"] = string(r[start:end])
	item["text_start"] = start
	item["text_total_characters"] = len(r)
	item["text_sha256"] = hashText(text)
	item["text_truncated"] = start > 0 || end < len(r)
	item["text_next_start"] = nil
	if end < len(r) {
		item["text_next_start"] = end
	}
}

func setContinuation(m map[string]any, o options) {
	delete(m, "continuation")
	if next := m["next_start"]; next != nil {
		n := o
		n.Start = intValue(next)
		if hash, ok := m["sha256"].(string); ok {
			n.ExpectHash = hash
		}
		m["continuation"] = action(n, "continue evidence from next_start")
		return
	}
	if next := m["next_offset"]; next != nil {
		n := o
		n.Offset = intValue(next)
		n.ItemStart = 0
		n.ItemHash = ""
		m["continuation"] = action(n, "continue list from next_offset")
	}
}

// Fragment fallback handles unusually large metadata or non-text structures.
// It is explicitly marked and lossless; consumers concatenate text, then parse JSON.
func responseFragment(w io.Writer, payload []byte, o options) error {
	text := string(payload)
	hash := hashText(text)
	if o.ResponseHash != "" && o.ResponseHash != hash {
		return errEvidenceChanged
	}
	r := []rune(text)
	start := min(o.ResponseStart, len(r))
	candidate := func(n int) map[string]any {
		m := map[string]any{"schema_version": schemaVersion, "format": "json_fragment", "text": string(r[start : start+n]), "start": start, "total_characters": len(r), "sha256": hash, "next_start": nil, "budget": map[string]any{"limit_characters": o.Budget, "used_characters": 0, "truncated": true}}
		if start+n < len(r) {
			m["next_start"] = start + n
			next := o
			next.ResponseStart = start + n
			next.ResponseHash = hash
			m["continuation"] = action(next, "concatenate response fragments, then parse JSON")
		}
		return m
	}
	lo, hi, best := 0, len(r)-start, -1
	for lo <= hi {
		mid := lo + (hi-lo)/2
		b, e := measured(candidate(mid))
		if e != nil {
			return e
		}
		if o.Budget == 0 || len([]rune(string(b))) <= o.Budget {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best < 0 || (best == 0 && start < len(r)) {
		return fmt.Errorf("budget too small for response metadata and continuation; increase --budget")
	}
	return writeMeasured(w, candidate(best))
}
