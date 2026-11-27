package app

import (
	"fmt"
	"regexp"

	"session-archaeologist/internal/history"
)

type hit struct {
	SessionID            string         `json:"session_id"`
	MessageID            string         `json:"message_id"`
	CallID               string         `json:"call_id,omitempty"`
	Type                 string         `json:"type"`
	Snippet              string         `json:"snippet"`
	Source               history.Source `json:"source"`
	UserID               string         `json:"user_id,omitempty"`
	ReplyID              string         `json:"reply_id,omitempty"`
	Tool                 string         `json:"tool,omitempty"`
	Status               string         `json:"status,omitempty"`
	MatchField           string         `json:"match_field"`
	MatchCount           int            `json:"match_count"`
	MatchCountLowerBound bool           `json:"match_count_is_lower_bound,omitempty"`
	Matches              []searchMatch  `json:"matches"`
	NextMatchOffset      *int           `json:"next_match_offset"`
	MoreMatches          *Action        `json:"more_matches,omitempty"`
	Context              Action         `json:"context"`
}

type searchMatch struct {
	Index   int    `json:"index"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Snippet string `json:"snippet"`
	Read    Action `json:"read"`
}

func search(sessions []history.Session, o options) (any, error) {
	return searchWithReader(nil, sessions, o)
}

func searchWithReader(reader history.Access, sessions []history.Session, o options) (any, error) {
	pattern := o.Query
	if !o.Regex {
		pattern = regexp.QuoteMeta(pattern)
	}
	if !o.CaseSensitive {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %w", err)
	}
	items := []hit{}
	total := 0
	selectorSession, selectorCall, selectorMessage := "", "", ""
	if o.Call != "" || o.Message != "" {
		count := 0
		for _, s := range sessions {
			if o.Call != "" {
				for _, c := range s.Calls {
					if c.ID == o.Call || c.NativeID == o.Call {
						count++
						selectorSession = s.ID
						selectorCall = c.ID
					}
				}
			} else {
				for _, m := range s.Messages {
					if m.ID == o.Message {
						count++
						selectorSession = s.ID
						selectorMessage = m.ID
					}
				}
			}
		}
		if count != 1 {
			return nil, fmt.Errorf("search record selector resolves to %d records; use an exact ID and one session", count)
		}
	}
	scope, err := history.ResolveScope(sessions, o.Reply, o.User)
	if err != nil {
		return nil, err
	}
	add := func(h hit, text string) {
		if o.MatchOffset == 0 && (total < o.Offset || o.Limit > 0 && len(items) >= o.Limit) {
			if re.MatchString(text) {
				total++
			}
			return
		}
		matchLimit := o.Matches
		if matchLimit == 0 {
			matchLimit = 3
		}
		maximum := max(4097, o.MatchOffset+matchLimit+1)
		locations := re.FindAllStringIndex(text, maximum)
		if len(locations) == 0 || o.MatchOffset >= len(locations) {
			return
		}
		index := total
		total++
		if index < o.Offset || o.Limit > 0 && len(items) >= o.Limit {
			return
		}
		h.MatchCount = len(locations)
		h.MatchCountLowerBound = len(locations) == maximum
		h.Matches = []searchMatch{}
		limit := o.Matches
		if limit == 0 {
			limit = 3
		}
		end := o.MatchOffset + min(limit, len(locations)-o.MatchOffset)
		view := "search"
		if h.MatchField == "input" {
			view = "input-text"
		}
		if h.MatchField == "output" {
			view = "output"
		}
		id := h.MessageID
		isCall := h.CallID != ""
		if isCall {
			id = h.CallID
		}
		for i := o.MatchOffset; i < end; i++ {
			loc := locations[i]
			before := []rune(text[:loc[0]])
			after := []rune(text[loc[0]:])
			start := len(before)
			finish := start + len([]rune(text[loc[0]:loc[1]]))
			snippet := string(before[max(0, len(before)-80):]) + string(after[:min(240, len(after))])
			h.Matches = append(h.Matches, searchMatch{Index: i, Start: start, End: finish, Snippet: snippet, Read: readAction(o, h.SessionID, id, view, max(0, start-80), hashText(text), isCall)})
		}
		h.Snippet = h.Matches[0].Snippet
		co := options{Command: "context", DB: o.DB, Sessions: []string{h.SessionID}, At: id, Before: 3, After: 3, Budget: o.Budget, Limit: 50}
		h.Context = action(withCache(o, co), "inspect surrounding events")
		if end < len(locations) {
			n := end
			h.NextMatchOffset = &n
			next := o
			next.Sessions = []string{h.SessionID}
			next.Offset = 0
			next.MatchOffset = n
			if isCall {
				next.Call = id
				next.Message = ""
			} else {
				next.Message = id
				next.Call = ""
			}
			a := action(next, "continue matches within this record")
			h.MoreMatches = &a
		}
		items = append(items, h)
	}
	for _, s := range sessions {
		if selectorSession != "" && s.ID != selectorSession {
			continue
		}
		if toolSearch(o) {
			candidates := []history.Call{}
			for _, c := range s.Calls {
				if selectorCall != "" && c.ID != selectorCall {
					continue
				}
				if selectorMessage != "" && c.MessageID != selectorMessage {
					continue
				}
				if !scope.Contains(c) {
					continue
				}
				if o.Status != "" && c.Status != o.Status {
					continue
				}
				if o.Failed && !c.Failed() {
					continue
				}
				if o.Tool != "" && c.Tool != o.Tool {
					continue
				}
				candidates = append(candidates, c)
			}
			visit := func(c history.Call) error {
				if !containsPath(c.RawPart(), o.Path) {
					return nil
				}
				text, field := unescape(c.RawPart()), "all"
				if o.In == "input" {
					text = unescape(c.Input)
					field = "input"
				}
				if o.In == "output" {
					text = c.OutputText()
					field = "output"
				}
				add(hit{SessionID: s.ID, MessageID: c.MessageID, CallID: c.ID, Type: "tool", Source: c.Source, UserID: c.UserID, ReplyID: c.ReplyID, Tool: c.Tool, Status: c.Status, MatchField: field}, text)
				return nil
			}
			if reader != nil {
				if e := reader.ForEachCall(candidates, o.In == "input" && o.Path == "", visit); e != nil {
					return nil, e
				}
			} else {
				for _, c := range candidates {
					if e := visit(c); e != nil {
						return nil, e
					}
				}
			}
		} else {
			visit := func(m history.Message) error {
				if selectorMessage != "" && m.ID != selectorMessage {
					return nil
				}
				if o.Type != "" && m.Type != o.Type {
					return nil
				}
				if !containsPath(m.Raw, o.Path) {
					return nil
				}
				add(hit{SessionID: s.ID, MessageID: m.ID, Type: m.Type, Source: m.Source, MatchField: "message"}, unescape(m.Raw))
				return nil
			}
			if reader != nil {
				if e := reader.ForEachMessage(s.ID, o.Type, selectorMessage, visit); e != nil {
					return nil, e
				}
			} else {
				for _, m := range s.Messages {
					if e := visit(m); e != nil {
						return nil, e
					}
				}
			}
		}
	}
	var next *int
	if o.Offset+len(items) < total {
		n := o.Offset + len(items)
		next = &n
	}
	return page[hit]{items, total, o.Offset, next}, nil
}
