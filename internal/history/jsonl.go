package history

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"session-archaeologist/internal/cache"
)

type LogReader struct {
	readRecord func(Source) (json.RawMessage, error)
	ctx        context.Context
	ref        SessionRef
	file       *os.File
	size       int64
	modified   time.Time
	stamp      string
	cache      *cache.Manager
	session    *Session
	stats      ReadStats
	closed     bool
}

func OpenLog(ctx context.Context, ref SessionRef, c *cache.Manager) (*LogReader, error) {
	f, e := os.Open(ref.File)
	if e != nil {
		return nil, e
	}
	info, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, e
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("session source is not a regular file")
	}
	stamp := ""
	for attempt := 0; attempt < 3; attempt++ {
		before, e := sourceStamp(ref.File)
		if e != nil {
			f.Close()
			return nil, e
		}
		snapshot, e := f.Stat()
		if e != nil {
			f.Close()
			return nil, e
		}
		after, e := sourceStamp(ref.File)
		if e != nil {
			f.Close()
			return nil, e
		}
		info = snapshot
		if before == after {
			stamp = before
			break
		}
	}
	pathInfo, e := os.Stat(ref.File)
	if e != nil || !os.SameFile(info, pathInfo) {
		f.Close()
		return nil, fmt.Errorf("JSONL source replaced while opening; retry")
	}
	return &LogReader{ctx: ctx, ref: ref, file: f, size: info.Size(), modified: info.ModTime(), stamp: stamp, cache: c}, nil
}
func (r *LogReader) Close() {
	if !r.closed {
		r.closed = true
		r.file.Close()
	}
}
func (r *LogReader) Metrics() ReadStats { return r.stats }

type logWire struct {
	Version   int           `json:"version"`
	Catalogue catalogueWire `json:"catalogue"`
	Coverage  Coverage      `json:"coverage"`
}

func (r *LogReader) Catalogue() ([]Session, error) {
	if r.session != nil {
		return []Session{*r.session}, nil
	}
	r.stats.Mode = "jsonl_catalogue"
	key := cache.Key("jsonl:"+r.ref.Provider+":"+r.ref.File, r.ref.ID)
	cacheStamp := r.stamp + ":adapter-2"
	if r.cache != nil && r.stamp != "" {
		if data, ok := r.cache.Get(key, cacheStamp); ok {
			var w logWire
			if json.Unmarshal(data, &w) == nil && w.Version == 2 && w.Catalogue.Meta.ID == Qualified(r.ref.Provider, r.ref.ID) && w.Catalogue.Meta.SourceFile == r.ref.File && r.validIndex(w.Catalogue) {
				s := w.Catalogue.Meta
				s.Messages = w.Catalogue.Messages
				s.Calls = w.Catalogue.Calls
				s.Conversation = w.Catalogue.Conversation
				s.Events = w.Catalogue.Events
				s.Coverage = w.Coverage
				s.CoverageLoaded = true
				s.compact = true
				r.session = &s
				r.refreshSidecars(r.session)
				if e := r.snapshotOK(); e != nil {
					return nil, e
				}
				r.stats.CacheBytes += int64(len(data))
				return []Session{s}, nil
			}
			r.stats.CacheDecodeMisses++
		}
	}
	s, e := r.build(false, false)
	if e != nil {
		return nil, e
	}
	if r.ref.Provider == "codex" {
		user, assistant, eventUser, eventAgent := false, false, false, false
		for _, entry := range s.Conversation {
			user = user || entry.Role == "user"
			assistant = assistant || entry.Role == "assistant"
		}
		for _, event := range s.Events {
			eventUser = eventUser || event.Type == "event_msg" && event.Preview == "user_message"
			eventAgent = eventAgent || event.Type == "event_msg" && event.Preview == "agent_message"
		}
		if !user && eventUser || !assistant && eventAgent {
			s, e = r.build(!user && eventUser, !assistant && eventAgent)
		}
		if e != nil {
			return nil, e
		}
	}
	r.session = &s
	if e := r.snapshotOK(); e != nil {
		return nil, e
	}
	if r.cache != nil && r.stamp != "" {
		estimate := int64(len(s.Messages))*240 + int64(len(s.Calls))*1600 + int64(len(s.Events))*700
		if estimate <= r.cache.MaxEntryBytes() {
			w := logWire{2, catalogueWire{1, s, s.Messages, s.Conversation, s.Calls, s.Events}, s.Coverage}
			data, e := json.Marshal(w)
			if e == nil {
				stamp, _ := sourceStamp(r.ref.File)
				if stamp == r.stamp {
					r.cache.Put(key, cacheStamp, data)
				} else {
					r.stats.SnapshotChanged = true
				}
			}
		} else {
			r.cache.SkipLarge()
		}
	}
	return []Session{s}, nil
}

type logRecord struct {
	Type           string          `json:"type"`
	UUID           string          `json:"uuid"`
	Parent         string          `json:"parentUuid"`
	SessionID      string          `json:"sessionId"`
	Timestamp      string          `json:"timestamp"`
	Cwd            string          `json:"cwd"`
	Subtype        string          `json:"subtype"`
	CompactSummary bool            `json:"isCompactSummary"`
	Meta           bool            `json:"isMeta"`
	ToolUseResult  json.RawMessage `json:"toolUseResult"`
	Message        struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Payload struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		SessionID string          `json:"session_id"`
		Cwd       string          `json:"cwd"`
		Role      string          `json:"role"`
		Phase     string          `json:"phase"`
		Channel   string          `json:"channel"`
		Content   json.RawMessage `json:"content"`
		Name      string          `json:"name"`
		CallID    string          `json:"call_id"`
		Arguments json.RawMessage `json:"arguments"`
		Input     json.RawMessage `json:"input"`
		Output    json.RawMessage `json:"output"`
		Message   string          `json:"message"`
		Text      string          `json:"text"`
	} `json:"payload"`
}
type logBlock struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	ToolID  string          `json:"tool_use_id"`
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"is_error"`
}
type logBuilder struct {
	r           *LogReader
	s           Session
	user        string
	pending     []int
	native      map[string]int
	parents     map[string]string
	users       map[string]string
	seen        map[string]bool
	results     map[string][]Source
	resultError map[string]bool
}

func (r *LogReader) scan(visit func([]byte, Source) error) error {
	reader := bufio.NewReader(io.NewSectionReader(r.file, 0, r.size))
	var offset, line int64
	for {
		if e := r.ctx.Err(); e != nil {
			return e
		}
		raw, e := reader.ReadBytes('\n')
		if len(raw) == 0 && e == io.EOF {
			break
		}
		line++
		src := Source{Provider: r.ref.Provider, File: r.ref.File, Line: line, ByteOffset: offset, ByteLength: int64(len(raw)), Seq: line, SessionID: Qualified(r.ref.Provider, r.ref.ID)}
		offset += int64(len(raw))
		body := bytes.TrimSpace(raw)
		if src.Line == 1 {
			body = bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf})
		}
		if len(body) > 0 {
			if !json.Valid(body) {
				if e == io.EOF {
					return visit(nil, src)
				}
				return fmt.Errorf("invalid JSON at %s:%d", r.ref.File, line)
			}
			r.stats.SourceBytes += int64(len(raw))
			r.stats.DecodedMessages++
			if err := visit(body, src); err != nil {
				return err
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	return nil
}

func (r *LogReader) build(fallbackUser, fallbackAssistant bool) (Session, error) {
	b := logBuilder{r: r, s: Session{ID: Qualified(r.ref.Provider, r.ref.ID), Provider: r.ref.Provider, SourceFile: r.ref.File, Title: r.ref.ID, compact: true}, native: map[string]int{}, parents: map[string]string{}, users: map[string]string{}, seen: map[string]bool{}, results: map[string][]Source{}, resultError: map[string]bool{}}
	b.s.Coverage = Coverage{Summary: CoverageSummary{SessionID: b.s.ID, HistoricalCompleteness: "unknown; original JSONL records only", ReadTracking: "not_tracked"}, Items: []CoverageItem{}}
	e := r.scan(func(raw []byte, src Source) error {
		if raw == nil {
			b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "incomplete_tail", Source: &src, Detail: "unfinished final JSONL record excluded from this snapshot"})
			return nil
		}
		var j logRecord
		if e := json.Unmarshal(raw, &j); e != nil {
			return e
		}
		id := j.UUID
		if r.ref.Provider == "codex" {
			id = j.Payload.ID
		}
		if id == "" {
			id = fmt.Sprintf("line_%09d", src.Line)
		}
		if b.seen[id] {
			id += fmt.Sprintf("#L%d", src.Line)
		}
		b.seen[id] = true
		src.MessageID = id
		created := int64(0)
		if t, e := time.Parse(time.RFC3339Nano, j.Timestamp); e == nil {
			created = t.UnixMilli()
		}
		typ := j.Type
		if r.ref.Provider == "codex" {
			if j.Type == "response_item" {
				switch j.Payload.Type {
				case "message":
					typ = j.Payload.Role
					if j.Payload.Phase == "analysis" || j.Payload.Channel == "analysis" {
						typ = "reasoning"
					}
				case "function_call", "custom_tool_call":
					typ = "assistant"
				case "function_call_output", "custom_tool_call_output":
					typ = "tool_result"
				default:
					typ = j.Payload.Type
				}
			} else if j.Type == "compacted" || j.Type == "context_compaction" {
				typ = "compaction"
			}
			if j.Type == "event_msg" {
				if fallbackUser && j.Payload.Type == "user_message" {
					typ = "user"
				}
				if fallbackAssistant && j.Payload.Type == "agent_message" {
					typ = "assistant"
				}
			}
		} else {
			if j.CompactSummary || j.Type == "system" && (j.Subtype == "compact_boundary" || j.Subtype == "compact_summary") {
				typ = "compaction"
			} else if j.Meta {
				typ = "synthetic"
			} else if j.Type == "user" {
				var blocks []logBlock
				if json.Unmarshal(j.Message.Content, &blocks) == nil {
					hasResult, hasText := false, false
					for _, block := range blocks {
						hasResult = hasResult || block.Type == "tool_result"
						hasText = hasText || block.Type == "text"
					}
					if hasResult && !hasText {
						typ = "tool_result"
					}
				}
			}
		}
		m := Message{ID: id, Type: typ, Seq: src.Seq, Created: created, Source: src}
		b.s.Messages = append(b.s.Messages, m)
		if j.Cwd != "" {
			b.s.Directory = j.Cwd
		}
		if j.Parent != "" {
			b.parents[id] = j.Parent
		}
		u := b.user
		if p, ok := b.users[j.Parent]; ok {
			u = p
		} else if r.ref.Provider == "claude" && j.Parent != "" {
			u = ""
		}
		b.users[id] = u
		if r.ref.Provider == "codex" {
			return b.codex(j, raw, m, fallbackUser, fallbackAssistant)
		}
		if j.SessionID != "" && !strings.EqualFold(j.SessionID, r.ref.ID) {
			return fmt.Errorf("Claude session ID mismatch at %s:%d", r.ref.File, src.Line)
		}
		return b.claude(j, raw, m)
	})
	if e != nil {
		return Session{}, e
	}
	if r.ref.Provider == "claude" {
		for _, m := range b.s.Messages {
			if parent := b.parents[m.ID]; parent != "" && !b.seen[parent] {
				b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "unresolved_parent", ID: m.ID, Relation: parent, Detail: "parent record is absent; no user-request ancestry inferred"})
			}
		}
	}
	// Link results even when they were recorded out of order.
	keys := []string{}
	for native := range b.results {
		keys = append(keys, native)
	}
	sort.Strings(keys)
	for _, native := range keys {
		sources := b.results[native]
		if index, ok := b.native[native]; ok && index >= 0 {
			c := &b.s.Calls[index]
			c.ResultSources = sources
			c.Status = "completed"
			if b.resultError[native] {
				c.Status = "error"
			}
		} else {
			for _, src := range sources {
				source := src
				b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "orphan_tool_result", ID: native, Source: &source, Detail: "result has no unambiguous recorded call"})
			}
		}
	}
	counts, unanswered := map[string]int{}, map[string]int{}
	for i := range b.s.Calls {
		c := &b.s.Calls[i]
		counts[c.UserID]++
		if c.ReplyID == "" {
			unanswered[c.UserID]++
		}
		if len(c.ResultSources) == 0 {
			b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "missing_tool_result", ID: c.ID, Source: &c.Source, Detail: "no matching result in this source snapshot"})
		}
	}
	for i := range b.s.Conversation {
		entry := &b.s.Conversation[i]
		entry.CallCount = len(entry.CallIDs)
		entry.CallIDs = nil
		if entry.Role == "user" {
			n, u := counts[entry.ID], unanswered[entry.ID]
			entry.TurnCallCount = &n
			entry.UnansweredCallCount = &u
		}
	}
	byID := map[string]Call{}
	for _, c := range b.s.Calls {
		byID[c.ID] = c
	}
	for i := range b.s.Events {
		if c, ok := byID[b.s.Events[i].ID]; ok {
			b.s.Events[i].ReplyID = c.ReplyID
			b.s.Events[i].Status = c.Status
			b.s.Events[i].ExitCode = c.ExitCode
		}
	}
	co := &b.s.Coverage.Summary
	co.Records = len(b.s.Messages)
	co.UnansweredCalls = 0
	for _, n := range unanswered {
		co.UnansweredCalls += n
	}
	if len(b.s.Messages) > 0 {
		first, last := b.s.Messages[0].Seq, b.s.Messages[len(b.s.Messages)-1].Seq
		co.FirstSeq = &first
		co.LastSeq = &last
	}
	b.s.CoverageLoaded = true
	r.refreshSidecars(&b.s)
	return b.s, nil
}

func (r *LogReader) refreshSidecars(s *Session) {
	if r.ref.Provider != "claude" {
		return
	}
	items := []CoverageItem{}
	for _, item := range s.Coverage.Items {
		if item.Kind != "subagent_file" {
			items = append(items, item)
		}
	}
	s.Coverage.Items = items
	dir := filepath.Join(filepath.Dir(r.ref.File), r.ref.ID, "subagents")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 && strings.HasSuffix(entry.Name(), ".jsonl") {
			s.Coverage.Items = append(s.Coverage.Items, CoverageItem{SessionID: s.ID, Kind: "subagent_file", Path: filepath.Join(dir, entry.Name()), Detail: "sidecar subagent source not expanded"})
		}
	}
}

func (b *logBuilder) event(m Message, id, typ, preview string, src Source) {
	b.s.Events = append(b.s.Events, Event{ID: id, SessionID: b.s.ID, MessageID: m.ID, Type: typ, UserID: b.users[m.ID], Created: m.Created, Preview: Preview(preview, 200), Source: src})
}
func (b *logBuilder) entry(m Message, id, role, text string, src Source) {
	u := b.users[m.ID]
	if role == "user" {
		u = id
		b.user = id
		b.users[m.ID] = id
		if b.s.Title == b.r.ref.ID && !strings.HasPrefix(strings.TrimSpace(text), "# AGENTS.md") && !strings.HasPrefix(strings.TrimSpace(text), "<environment_context>") {
			b.s.Title = Preview(text, 100)
		}
	}
	e := Entry{ID: id, SessionID: b.s.ID, MessageID: m.ID, Role: role, UserID: u, Text: Preview(text, 240), TextCharacters: textCharacters(text), TextDeferred: textCharacters(text) > 240, Created: m.Created, Source: src, CallIDs: []string{}}
	if role == "assistant" {
		remaining := []int{}
		for _, i := range b.pending {
			c := &b.s.Calls[i]
			eligible := c.UserID == u
			if b.r.ref.Provider == "claude" && c.MessageID != m.ID {
				eligible = eligible && b.ancestor(c.MessageID, m.ID)
			}
			if eligible {
				c.ReplyID = id
				e.CallIDs = append(e.CallIDs, c.ID)
			} else {
				remaining = append(remaining, i)
			}
		}
		b.pending = remaining
	}
	b.s.Conversation = append(b.s.Conversation, e)
	b.event(m, id, role, text, src)
}
func (b *logBuilder) ancestor(parent, child string) bool {
	seen := map[string]bool{}
	for child != "" && !seen[child] {
		if child == parent {
			return true
		}
		seen[child] = true
		child = b.parents[child]
	}
	return false
}
func (b *logBuilder) call(m Message, id, native, name string, input json.RawMessage, src Source) {
	if len(input) == 0 {
		input = json.RawMessage("null")
	}
	c := Call{ID: id, SessionID: b.s.ID, MessageID: m.ID, NativeID: native, UserID: b.users[m.ID], Tool: name, Status: "pending", Input: input, Source: src, InputPreview: InputPreview(input, 240), InputCharacters: textCharacters(string(input))}
	if b.r.ref.Provider == "claude" {
		c.InputPointer = src.Pointer + "/input"
	}
	c.StoredFiles = fileOperations(c)
	c.Input = nil
	if _, ok := b.native[native]; ok {
		b.native[native] = -1
	} else {
		b.native[native] = len(b.s.Calls)
	}
	b.s.Calls = append(b.s.Calls, c)
	b.pending = append(b.pending, len(b.s.Calls)-1)
	b.event(m, id, "tool", c.InputPreview, src)
	e := &b.s.Events[len(b.s.Events)-1]
	e.Tool = name
	e.Status = "pending"
}
func (b *logBuilder) result(m Message, native string, raw json.RawMessage, src Source, isError bool) {
	b.results[native] = append(b.results[native], src)
	b.resultError[native] = b.resultError[native] || isError
	b.event(m, fmt.Sprintf("%s@result:%s", m.ID, native), "tool_result", "Tool result recorded", src)
	if i, ok := b.native[native]; ok && i >= 0 {
		c := &b.s.Calls[i]
		text, nontext := plainText(raw)
		if n := recordedExit(text); n != nil && b.r.ref.Provider == "codex" {
			c.ExitCode = n
		}
		if nontext {
			b.s.Coverage.Summary.NonTextBlocks++
			b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "nontext_content", ID: c.ID, Source: &src, Detail: "non-text result retained in raw linked records"})
		}
	}
}

func (b *logBuilder) codex(j logRecord, raw []byte, m Message, fallbackUser, fallbackAssistant bool) error {
	p := j.Payload
	src := m.Source
	if j.Type == "session_meta" {
		id := p.ID
		if id == "" {
			id = p.SessionID
		}
		if id != "" && !strings.EqualFold(id, b.r.ref.ID) {
			return fmt.Errorf("Codex session ID mismatch")
		}
		b.s.Directory = p.Cwd
		b.event(m, m.ID, "session_meta", "Session metadata", src)
		return nil
	}
	if j.Type == "compacted" || j.Type == "compaction" || j.Type == "context_compaction" {
		b.compaction(m)
		return nil
	}
	if j.Type != "response_item" {
		if j.Type == "event_msg" && (fallbackUser && p.Type == "user_message" || fallbackAssistant && p.Type == "agent_message") {
			role := "user"
			if p.Type == "agent_message" {
				role = "assistant"
			}
			src.Pointer = "/payload/message"
			text := p.Message
			if text == "" {
				text = p.Text
				src.Pointer = "/payload/text"
			}
			b.entry(m, m.ID, role, text, src)
		} else {
			b.event(m, m.ID, j.Type, Preview(p.Type, 100), src)
		}
		return nil
	}
	src.Pointer = "/payload"
	switch p.Type {
	case "message":
		if p.Phase == "analysis" || p.Channel == "analysis" {
			b.event(m, m.ID, "reasoning", "Internal assistant message", src)
			return nil
		}
		if p.Role != "user" && p.Role != "assistant" {
			b.event(m, m.ID, p.Role, "Internal message", src)
			return nil
		}
		var blocks []logBlock
		if e := json.Unmarshal(p.Content, &blocks); e != nil {
			return e
		}
		for i, block := range blocks {
			if block.Type == "input_text" || block.Type == "output_text" || block.Type == "text" {
				s := src
				s.Pointer = fmt.Sprintf("/payload/content/%d/text", i)
				id := fmt.Sprintf("%s@%d", m.ID, i)
				if p.Role == "user" {
					id = m.ID + fmt.Sprintf("@%d", i)
				}
				b.entry(m, id, p.Role, block.Text, s)
			}
		}
	case "function_call", "custom_tool_call":
		input := p.Input
		if p.Type == "function_call" {
			input = p.Arguments
			var args string
			if json.Unmarshal(input, &args) == nil {
				if json.Valid([]byte(args)) {
					input = json.RawMessage(args)
				} else {
					input, _ = json.Marshal(args)
				}
			}
		}
		b.call(m, m.ID+"@0", p.CallID, p.Name, input, src)
		if p.Type == "function_call" {
			b.s.Calls[len(b.s.Calls)-1].InputPointer = "/payload/arguments"
		} else {
			b.s.Calls[len(b.s.Calls)-1].InputPointer = "/payload/input"
		}
	case "function_call_output", "custom_tool_call_output":
		b.result(m, p.CallID, p.Output, src, false)
	default:
		b.event(m, m.ID, p.Type, "Internal response item", src)
	}
	return nil
}
func (b *logBuilder) claude(j logRecord, raw []byte, m Message) error {
	if j.CompactSummary || j.Type == "system" && (j.Subtype == "compact_boundary" || j.Subtype == "compact_summary") {
		b.compaction(m)
		return nil
	}
	if j.Type != "user" && j.Type != "assistant" {
		b.event(m, m.ID, j.Type, j.Subtype, m.Source)
		return nil
	}
	if j.Meta {
		b.event(m, m.ID, "synthetic", "Internal message", m.Source)
		return nil
	}
	var text string
	if json.Unmarshal(j.Message.Content, &text) == nil {
		src := m.Source
		src.Pointer = "/message/content"
		if strings.TrimSpace(text) != "" {
			b.entry(m, m.ID, j.Type, text, src)
		}
		return nil
	}
	var blocks []logBlock
	if e := json.Unmarshal(j.Message.Content, &blocks); e != nil {
		return e
	}
	for i, block := range blocks {
		src := m.Source
		src.Pointer = fmt.Sprintf("/message/content/%d", i)
		id := fmt.Sprintf("%s@%d", m.ID, i)
		switch block.Type {
		case "text":
			if strings.TrimSpace(block.Text) != "" {
				src.Pointer += "/text"
				b.entry(m, id, j.Type, block.Text, src)
			}
		case "tool_use":
			b.call(m, id, block.ID, block.Name, block.Input, src)
		case "tool_result":
			b.result(m, block.ToolID, block.Content, src, block.IsError)
			if index, ok := b.native[block.ToolID]; ok && index >= 0 {
				var meta struct {
					ExitCode  *int  `json:"exitCode"`
					Exit      *int  `json:"exit_code"`
					Truncated *bool `json:"truncated"`
				}
				_ = json.Unmarshal(j.ToolUseResult, &meta)
				c := &b.s.Calls[index]
				if meta.ExitCode != nil {
					c.ExitCode = meta.ExitCode
				} else if meta.Exit != nil {
					c.ExitCode = meta.Exit
				}
				c.ResultTruncated = meta.Truncated
				if meta.Truncated != nil && *meta.Truncated {
					b.s.Coverage.Summary.TruncatedResults++
					b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "truncated_result", ID: c.ID, Source: &c.Source, Detail: "source reports truncated tool output"})
				}
			}
		case "thinking", "redacted_thinking":
			b.event(m, id, "reasoning", "Reasoning recorded", src)
		default:
			b.event(m, id, block.Type, "Non-text message content", src)
			b.s.Coverage.Summary.UserAttachments++
		}
	}
	return nil
}
func (b *logBuilder) compaction(m Message) {
	b.s.Coverage.Summary.Compactions++
	src := m.Source
	b.s.Conversation = append(b.s.Conversation, Entry{ID: m.ID, SessionID: b.s.ID, MessageID: m.ID, Role: "compaction", UserID: b.users[m.ID], Text: "Context compaction; inspect original message", Created: m.Created, Source: src})
	b.event(m, m.ID, "compaction", "Context compaction", src)
}

var exitPattern = regexp.MustCompile(`(?mi)^(?:process exited with code|exit code:|exited with code)\s*(-?\d+)\s*$`)

func recordedExit(text string) *int {
	for _, marker := range []string{"\nFinal output:", "\nOutput:"} {
		if i := strings.Index(text, marker); i >= 0 {
			text = text[:i]
		}
	}
	if m := exitPattern.FindStringSubmatch(text); m != nil {
		if n, e := strconv.Atoi(m[1]); e == nil {
			return &n
		}
	}
	var obj struct {
		ExitCode *int `json:"exit_code"`
	}
	if json.Unmarshal([]byte(text), &obj) == nil {
		return obj.ExitCode
	}
	return nil
}

func plainText(raw json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, false
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) == nil {
		var texts []string
		nontext := false
		for _, block := range blocks {
			var b logBlock
			if json.Unmarshal(block, &b) == nil && (b.Type == "text" || b.Type == "input_text" || b.Type == "output_text") {
				texts = append(texts, b.Text)
			} else {
				nontext = true
			}
		}
		return strings.Join(texts, "\n"), nontext
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	return string(raw), false
}

func pointer(raw json.RawMessage, path string) (json.RawMessage, error) {
	if path == "" {
		return raw, nil
	}
	for _, key := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		key = strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
		if len(raw) > 0 && raw[0] == '[' {
			var a []json.RawMessage
			if e := json.Unmarshal(raw, &a); e != nil {
				return nil, e
			}
			i, e := strconv.Atoi(key)
			if e != nil || i < 0 || i >= len(a) {
				return nil, fmt.Errorf("source array position missing")
			}
			raw = a[i]
		} else {
			var obj map[string]json.RawMessage
			if e := json.Unmarshal(raw, &obj); e != nil {
				return nil, e
			}
			value, ok := obj[key]
			if !ok {
				return nil, fmt.Errorf("source field %s missing", key)
			}
			raw = value
		}
	}
	return raw, nil
}
func (r *LogReader) read(src Source) (json.RawMessage, error) {
	if r.readRecord != nil {
		return r.readRecord(src)
	}
	if src.File != r.ref.File || src.ByteOffset < 0 || src.ByteLength < 0 || src.ByteOffset+src.ByteLength > r.size {
		return nil, fmt.Errorf("invalid JSONL source range")
	}
	if e := r.ctx.Err(); e != nil {
		return nil, e
	}
	if e := r.snapshotOK(); e != nil {
		return nil, e
	}
	data := make([]byte, src.ByteLength)
	if _, e := r.file.ReadAt(data, src.ByteOffset); e != nil {
		return nil, e
	}
	r.stats.SourceBytes += int64(len(data))
	raw := json.RawMessage(bytes.TrimSpace(data))
	r.stats.DecodedMessages++
	if src.ByteOffset == 0 {
		raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("source changed at %s:%d", src.File, src.Line)
	}
	return pointer(raw, src.Pointer)
}

func (r *LogReader) snapshotOK() error {
	info, e := r.file.Stat()
	if e != nil {
		return e
	}
	pathInfo, e := os.Stat(r.ref.File)
	if e != nil {
		return e
	}
	if !os.SameFile(info, pathInfo) || info.Size() < r.size || info.Size() == r.size && !info.ModTime().Equal(r.modified) {
		return fmt.Errorf("JSONL source changed during query; retry")
	}
	return nil
}

func (r *LogReader) validIndex(w catalogueWire) bool {
	valid := func(s Source) bool {
		return s.File == r.ref.File && s.Provider == r.ref.Provider && s.SessionID == Qualified(r.ref.Provider, r.ref.ID) && s.ByteOffset >= 0 && s.ByteLength >= 0 && s.ByteOffset <= r.size && s.ByteLength <= r.size-s.ByteOffset
	}
	for _, m := range w.Messages {
		if len(m.Raw) > 0 || !valid(m.Source) {
			return false
		}
	}
	for _, c := range w.Calls {
		if len(c.Input) > 0 || !valid(c.Source) {
			return false
		}
		for _, s := range c.ResultSources {
			if !valid(s) {
				return false
			}
		}
	}
	for _, e := range w.Conversation {
		if !valid(e.Source) {
			return false
		}
	}
	return true
}

func (r *LogReader) Selected(command, mid, cid string) ([]Session, error) {
	ss, e := r.Catalogue()
	if e != nil {
		return nil, e
	}
	s := ss[0]
	if command == "message" {
		s.Messages = nil
		for _, m := range ss[0].Messages {
			if m.ID == mid {
				m.Raw, e = r.read(m.Source)
				if e != nil {
					return nil, e
				}
				s.Messages = append(s.Messages, m)
			}
		}
	} else {
		s.Calls = nil
		for _, c := range ss[0].Calls {
			if c.ID == cid || c.NativeID == cid {
				if e = r.HydrateCall(&c, false); e != nil {
					return nil, e
				}
				s.Calls = append(s.Calls, c)
			}
		}
	}
	return []Session{s}, nil
}
func (r *LogReader) HydrateEntries(entries []Entry, calls []Call, ids bool) error {
	for i := range entries {
		e := &entries[i]
		if ids {
			e.CallIDs = []string{}
			for _, c := range calls {
				if c.SessionID == e.SessionID && c.ReplyID == e.ID {
					e.CallIDs = append(e.CallIDs, c.ID)
				}
			}
		}
		if e.TextDeferred {
			raw, err := r.read(e.Source)
			if err != nil {
				return err
			}
			e.Text, _ = plainText(raw)
			e.TextDeferred = false
		}
	}
	return nil
}
func (r *LogReader) HydrateCall(c *Call, inputOnly bool) error {
	callSource := c.Source
	callSource.Pointer = ""
	callRecord, e := r.read(callSource)
	if e != nil {
		return e
	}
	raw, e := pointer(callRecord, c.Source.Pointer)
	if e != nil {
		return e
	}
	var obj struct {
		Type      string          `json:"type"`
		Arguments json.RawMessage `json:"arguments"`
		Input     json.RawMessage `json:"input"`
	}
	if e = json.Unmarshal(raw, &obj); e != nil {
		return e
	}
	input := obj.Input
	if obj.Type == "function_call" {
		input = obj.Arguments
		var text string
		if json.Unmarshal(input, &text) == nil {
			if json.Valid([]byte(text)) {
				input = json.RawMessage(text)
			} else {
				input, _ = json.Marshal(text)
			}
		}
	}
	if len(input) == 0 {
		input = json.RawMessage("null")
	}
	c.Input = input
	if inputOnly {
		return nil
	}
	results := []json.RawMessage{}
	texts := []string{}
	blocks := []map[string]any{}
	nontext := false
	for _, src := range c.ResultSources {
		resultSource := src
		resultSource.Pointer = ""
		record, e := r.read(resultSource)
		if e != nil {
			return e
		}
		result, e := pointer(record, src.Pointer)
		if e != nil {
			return e
		}
		results = append(results, record)
		var block struct {
			Content json.RawMessage `json:"content"`
			Output  json.RawMessage `json:"output"`
		}
		if e = json.Unmarshal(result, &block); e != nil {
			return e
		}
		data := block.Content
		if src.Provider == "codex" {
			data = block.Output
		}
		text, nt := plainText(data)
		texts = append(texts, text)
		if nt {
			nontext = true
		}
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	if nontext {
		blocks = append(blocks, map[string]any{"type": "nontext_reference"})
	}
	content, _ := json.Marshal(blocks)
	metadata, _ := json.Marshal(map[string]any{"status": c.Status, "linked_result_records": len(results), "exit": c.ExitCode, "result_sources": c.ResultSources})
	c.Result = &ToolResult{Text: strings.Join(texts, "\n"), Content: content, Metadata: metadata}
	c.Raw, _ = json.Marshal(map[string]any{"format": "linked_original_records", "call": callRecord, "results": results, "call_source": c.Source, "result_sources": c.ResultSources})
	return nil
}
func (r *LogReader) ForEachMessage(sid, typ, mid string, visit func(Message) error) error {
	ss, e := r.Catalogue()
	if e != nil {
		return e
	}
	for _, m := range ss[0].Messages {
		if typ != "" && m.Type != typ || mid != "" && m.ID != mid {
			continue
		}
		raw, e := r.read(m.Source)
		if e != nil {
			return e
		}
		m.Raw = raw
		if e = visit(m); e != nil {
			return e
		}
	}
	return nil
}
func (r *LogReader) ForEachCall(calls []Call, inputOnly bool, visit func(Call) error) error {
	for _, c := range calls {
		if e := r.HydrateCall(&c, inputOnly); e != nil {
			return e
		}
		if e := visit(c); e != nil {
			return e
		}
	}
	return nil
}
