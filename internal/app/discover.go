package app

import (
	"context"
	"io"
	"session-archaeologist/internal/history"
)

func writeJSON(w io.Writer, v any) error {
	b, e := encodeJSON(v)
	if e != nil {
		return e
	}
	var n int
	n, e = w.Write(b)
	if e == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return e
}

func discoverSessions(ctx context.Context, o options, w io.Writer) error {
	items, warnings, e := history.Discover(ctx, history.Roots{DB: o.DB, Codex: o.CodexHome, Claude: o.ClaudeHome}, history.DiscoveryOptions{Provider: o.Provider, Project: o.Project, Query: o.Query, Recent: o.Recent})
	if e != nil {
		return e
	}
	type row struct {
		history.DiscoveredSession
		Read Action `json:"read"`
	}
	rows := make([]row, 0, len(items))
	for _, v := range items {
		n := withCache(o, options{Command: "conversation", DB: o.DB, Sessions: []string{v.SessionID}, Limit: 50, Budget: o.Budget})
		n.SourceMap = map[string]string{}
		if v.File != "" {
			n.SourceMap[v.SessionID] = v.File
		}
		rows = append(rows, row{v, action(n, "read this session's direct conversation")})
	}
	p := paginate(rows, o.Offset, o.Limit)
	payload := map[string]any{"items": p.Items, "total": p.Total, "offset": p.Offset, "next_offset": p.Next, "warnings": warnings, "order": "modified_desc", "title_note": "Native titles may be previews from the first 64 KiB; query searches these previews and IDs."}
	o.Command = "discover"
	return writeResponse(w, payload, o, nil)
}
