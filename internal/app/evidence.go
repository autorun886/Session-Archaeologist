package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"session-archaeologist/internal/history"
)

type page[T any] struct {
	Items  []T  `json:"items"`
	Total  int  `json:"total"`
	Offset int  `json:"offset"`
	Next   *int `json:"next_offset"`
}

func paginate[T any](items []T, offset, limit int) page[T] {
	total := len(items)
	start := min(offset, total)
	end := total
	if limit > 0 {
		end = start + min(limit, total-start)
	}
	var next *int
	if end < total {
		n := end
		next = &n
	}
	part := items[start:end]
	if part == nil {
		part = []T{}
	}
	return page[T]{part, total, offset, next}
}

type rawEvidence struct {
	SessionID string          `json:"session_id"`
	ID        string          `json:"id"`
	Source    history.Source  `json:"source"`
	Raw       json.RawMessage `json:"raw,omitempty"`
	RawText   string          `json:"raw_text,omitempty"`
	Start     int             `json:"start"`
	Total     int             `json:"total_characters"`
	Next      *int            `json:"next_start"`
	SHA256    string          `json:"sha256"`
	Partial   bool            `json:"partial"`
}

func evidence(sid, id string, source history.Source, raw json.RawMessage, o options) rawEvidence {
	fragment, total, end := textRange(string(raw), o.Start, viewLength(o))
	start := min(o.Start, total)
	e := rawEvidence{SessionID: sid, ID: id, Source: source, Start: start, Total: total}
	e.SHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	e.Partial = start > 0 || end < total
	if start == 0 && end == total {
		e.Raw = raw
	} else {
		e.RawText = fragment
	}
	if end < total {
		n := end
		e.Next = &n
	}
	return e
}

func hashText(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

// Search decoded strings as well as JSON keys, so Windows paths and Unicode
// queries match their actual text rather than requiring JSON escaping.
func unescape(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	var b strings.Builder
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			b.WriteString(x)
			b.WriteByte('\n')
		case []any:
			for _, a := range x {
				walk(a)
			}
		case map[string]any: // JSON encoding gives deterministic key ordering.
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				b.WriteString(k)
				b.WriteByte('\n')
				walk(x[k])
			}
		}
	}
	walk(v)
	return b.String()
}
