// Package history exposes read-only session evidence independently of the CLI.
package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type Source struct {
	Encoding      string `json:"encoding,omitempty"`
	Provider      string `json:"provider,omitempty"`
	File          string `json:"file,omitempty"`
	Line          int64  `json:"line,omitempty"`
	ByteOffset    int64  `json:"byte_offset,omitempty"`
	ByteLength    int64  `json:"byte_length,omitempty"`
	Database      string `json:"database,omitempty"`
	Table         string `json:"table,omitempty"`
	RecordKey     string `json:"record_key,omitempty"`
	RecordPointer string `json:"record_json_pointer,omitempty"`
	SessionID     string `json:"session_id"`
	MessageID     string `json:"message_id,omitempty"`
	Seq           int64  `json:"seq"`
	Pointer       string `json:"json_pointer,omitempty"`
	Ordinal       *int   `json:"part_ordinal,omitempty"`
}

type Message struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Seq         int64           `json:"seq"`
	Created     int64           `json:"created"`
	Raw         json.RawMessage `json:"raw,omitempty"`
	Source      Source          `json:"source"`
	Attachments int             `json:"attachments,omitempty"`
}

type Entry struct {
	ID                  string   `json:"id"`
	SessionID           string   `json:"session_id"`
	MessageID           string   `json:"message_id"`
	Role                string   `json:"role"`
	Text                string   `json:"text"`
	Created             int64    `json:"created"`
	CallIDs             []string `json:"call_ids,omitempty"`
	CallCount           int      `json:"call_count"`
	UserID              string   `json:"user_id,omitempty"`
	TurnCallCount       *int     `json:"turn_call_count,omitempty"`
	UnansweredCallCount *int     `json:"unanswered_call_count,omitempty"`
	Source              Source   `json:"source"`
	TextSources         []Source `json:"text_sources,omitempty"`
	Status              string   `json:"status,omitempty"`
	TextCharacters      int      `json:"text_characters,omitempty"`
	TextDeferred        bool     `json:"text_deferred,omitempty"`
}

type Call struct {
	ID               string          `json:"id"`
	SessionID        string          `json:"session_id"`
	MessageID        string          `json:"message_id"`
	NativeID         string          `json:"native_id,omitempty"`
	ReplyID          string          `json:"reply_id,omitempty"`
	UserID           string          `json:"user_id,omitempty"`
	Tool             string          `json:"tool"`
	Status           string          `json:"status"`
	NestedToolErrors int             `json:"nested_tool_errors,omitempty"`
	ExitCode         *int            `json:"exit_code,omitempty"`
	ResultTruncated  *bool           `json:"result_truncated,omitempty"`
	Input            json.RawMessage `json:"input,omitempty"`
	Source           Source          `json:"source"`
	Raw              json.RawMessage `json:"-"`
	InputPreview     string          `json:"stored_input_preview,omitempty"`
	InputCharacters  int             `json:"stored_input_characters,omitempty"`
	StoredFiles      []FileOperation `json:"stored_files,omitempty"`
	Inventory        json.RawMessage `json:"stored_inventory,omitempty"`
	ResultSources    []Source        `json:"result_sources,omitempty"`
	InputPointer     string          `json:"input_pointer,omitempty"`
	Result           *ToolResult     `json:"-"`
}

type Session struct {
	Provider       string          `json:"provider,omitempty"`
	SourceFile     string          `json:"source_file,omitempty"`
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Directory      string          `json:"directory"`
	ParentID       string          `json:"parent_id,omitempty"`
	ForkSessionID  string          `json:"fork_session_id,omitempty"`
	ForkBoundary   json.RawMessage `json:"fork_boundary,omitempty"`
	Messages       []Message       `json:"-"`
	Conversation   []Entry         `json:"-"`
	Calls          []Call          `json:"-"`
	Events         []Event         `json:"-"`
	Coverage       Coverage        `json:"-"`
	CoverageLoaded bool            `json:"-"`
	compact        bool
}

type Store struct {
	db   *sql.DB
	path string
}

func Open(path string) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uriPath := filepath.ToSlash(abs)
	// A drive letter needs an absolute URI path; file://C:/... would be
	// interpreted as a host and rejected by SQLite on Windows.
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open OpenCode database: %w", err)
	}
	return &Store{db: db, path: abs}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Load fully materializes all source bodies, including records before compaction.
// Interactive callers should use Begin with Catalogue/Selected and lazy hydration.
func (s *Store) Load(ctx context.Context, ids []string) ([]Session, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var out []Session
	for _, id := range ids {
		var sess Session
		var parent, fork, boundary sql.NullString
		err = tx.QueryRowContext(ctx, `SELECT id,coalesce(title,''),directory,parent_id,fork_session_id,fork_boundary FROM session_v2 WHERE id=?`, id).Scan(&sess.ID, &sess.Title, &sess.Directory, &parent, &fork, &boundary)
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("session %s not found in %s", id, s.path)
		}
		if err != nil {
			return nil, fmt.Errorf("read OpenCode session_v2 schema: %w", err)
		}
		sess.ParentID = parent.String
		sess.ForkSessionID = fork.String
		if boundary.Valid {
			sess.ForkBoundary, _ = json.Marshal(boundary.String)
		}
		rows, e := tx.QueryContext(ctx, `SELECT id,type,seq,time_created,data FROM session_message WHERE session_id=? ORDER BY seq,id`, id)
		if e != nil {
			return nil, e
		}
		for rows.Next() {
			var m Message
			var raw string
			if e = rows.Scan(&m.ID, &m.Type, &m.Seq, &m.Created, &raw); e != nil {
				rows.Close()
				return nil, e
			}
			m.Raw = json.RawMessage(raw)
			m.Source = Source{Database: s.path, Table: "session_message", SessionID: id, MessageID: m.ID, Seq: m.Seq}
			sess.Messages = append(sess.Messages, m)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return nil, e
		}
		// Newer OpenCode versions can normalize assistant parts into session_part.
		var hasParts int
		if e = tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='session_part'`).Scan(&hasParts); e != nil {
			return nil, e
		}
		parts := map[string][]storedPart{}
		if hasParts > 0 {
			pr, e := tx.QueryContext(ctx, `SELECT message_id,ordinal,data FROM session_part WHERE session_id=? ORDER BY message_id,ordinal`, id)
			if e != nil {
				return nil, e
			}
			for pr.Next() {
				var p storedPart
				var mid string
				var raw string
				if e = pr.Scan(&mid, &p.Ordinal, &raw); e != nil {
					pr.Close()
					return nil, e
				}
				p.Raw = json.RawMessage(raw)
				parts[mid] = append(parts[mid], p)
			}
			e = pr.Err()
			pr.Close()
			if e != nil {
				return nil, e
			}
		}
		if e = assemble(&sess, parts); e != nil {
			return nil, e
		}
		if e = loadCoverage(ctx, tx, &sess, ids); e != nil {
			return nil, e
		}
		out = append(out, sess)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

type storedPart struct {
	Ordinal int
	Raw     json.RawMessage
}
type envelope struct {
	Text    string            `json:"text"`
	Summary string            `json:"summary"`
	Status  string            `json:"status"`
	Content []json.RawMessage `json:"content"`
}
type part struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	ID     string `json:"id"`
	CallID string `json:"callID"`
	Name   string `json:"name"`
	Tool   string `json:"tool"`
	State  struct {
		Status   string          `json:"status"`
		Input    json.RawMessage `json:"input"`
		Metadata struct {
			Exit      *int  `json:"exit"`
			ExitCode  *int  `json:"exitCode"`
			Truncated *bool `json:"truncated"`
			ToolCalls []struct {
				Status string `json:"status"`
			} `json:"toolCalls"`
		} `json:"metadata"`
	} `json:"state"`
}

func assemble(s *Session, normalized map[string][]storedPart) error {
	b := assembler{s: s}
	for _, m := range s.Messages {
		if err := b.add(m, normalized[m.ID]); err != nil {
			return err
		}
	}
	b.finish()
	return nil
}

type assembler struct {
	s       *Session
	pending []int
	userID  string
}

func (b *assembler) add(m Message, normalized []storedPart) error {
	s := b.s
	var env envelope
	if err := json.Unmarshal(m.Raw, &env); err != nil {
		return fmt.Errorf("session %s message %s: %w", s.ID, m.ID, err)
	}
	if m.Type == "user" {
		// A new request closes the preceding execution interval. Unanswered calls
		// remain discoverable through calls --all rather than leaking to a later turn.
		b.pending = nil
		b.userID = m.ID
		s.Conversation = append(s.Conversation, Entry{ID: m.ID, SessionID: s.ID, MessageID: m.ID, Role: "user", Text: env.Text, Created: m.Created, CallIDs: []string{}, Source: m.Source})
		s.Events = append(s.Events, messageEvent(m, b.userID, env.Text))
		return nil
	}
	if m.Type == "compaction" {
		s.Conversation = append(s.Conversation, Entry{ID: m.ID, SessionID: s.ID, MessageID: m.ID, Role: "compaction", Text: "Context compaction (" + env.Status + "); inspect with message --message " + m.ID, Created: m.Created, CallIDs: []string{}, Source: m.Source, Status: env.Status})
		s.Events = append(s.Events, messageEvent(m, b.userID, env.Status))
		return nil
	}
	if m.Type != "assistant" {
		s.Events = append(s.Events, messageEvent(m, b.userID, env.Text))
		return nil
	}
	ps := []storedPart{}
	for i, r := range env.Content {
		ps = append(ps, storedPart{i, r})
	}
	normalizedParts := false
	textOutsideContent := false
	if len(ps) == 0 && len(normalized) > 0 {
		ps = normalized
		normalizedParts = true
	}
	// Some versions store direct assistant text outside content.
	if len(ps) == 0 && env.Text != "" {
		textOutsideContent = true
		r, _ := json.Marshal(part{Type: "text", Text: env.Text})
		ps = append(ps, storedPart{0, r})
	}
	if len(ps) == 0 {
		s.Events = append(s.Events, messageEvent(m, b.userID, ""))
	}
	for _, sp := range ps {
		var p part
		if err := json.Unmarshal(sp.Raw, &p); err != nil {
			return fmt.Errorf("part in %s: %w", m.ID, err)
		}
		source := m.Source
		source.Pointer = fmt.Sprintf("/content/%d", sp.Ordinal)
		if textOutsideContent {
			source.Pointer = "/text"
		}
		if normalizedParts {
			source.Table = "session_part"
			source.Pointer = ""
			ordinal := sp.Ordinal
			source.Ordinal = &ordinal
		}
		id := fmt.Sprintf("%s@%d", m.ID, sp.Ordinal)
		ev := Event{ID: id, SessionID: s.ID, MessageID: m.ID, Type: p.Type, UserID: b.userID, Created: m.Created, Source: source, Preview: Preview(p.Text, 200)}
		if p.Type == "reasoning" {
			ev.Preview = "Reasoning recorded; inspect original message if needed"
		}
		switch p.Type {
		case "tool":
			name := p.Name
			if name == "" {
				name = p.Tool
			}
			native := p.ID
			if native == "" {
				native = p.CallID
			}
			input := p.State.Input
			if len(input) == 0 {
				input = json.RawMessage("null")
			}
			exit := p.State.Metadata.Exit
			if exit == nil {
				exit = p.State.Metadata.ExitCode
			}
			s.Calls = append(s.Calls, Call{ID: id, SessionID: s.ID, MessageID: m.ID, NativeID: native, UserID: b.userID, Tool: name, Status: p.State.Status, ExitCode: exit, ResultTruncated: p.State.Metadata.Truncated, Input: input, Source: source, Raw: sp.Raw})
			for _, nested := range p.State.Metadata.ToolCalls {
				if nested.Status == "error" || nested.Status == "failed" {
					s.Calls[len(s.Calls)-1].NestedToolErrors++
				}
			}
			ev.Tool = name
			ev.Status = p.State.Status
			ev.ExitCode = exit
			ev.Preview = InputPreview(input, 200)
			b.pending = append(b.pending, len(s.Calls)-1)
		case "text":
			if strings.TrimSpace(p.Text) == "" {
				s.Events = append(s.Events, ev)
				continue
			}
			entry := Entry{ID: id, SessionID: s.ID, MessageID: m.ID, Role: "assistant", Text: p.Text, Created: m.Created, CallIDs: []string{}, Source: source}
			for _, i := range b.pending {
				s.Calls[i].ReplyID = id
				entry.CallIDs = append(entry.CallIDs, s.Calls[i].ID)
			}
			b.pending = nil
			s.Conversation = append(s.Conversation, entry)
		}
		s.Events = append(s.Events, ev)
	}
	return nil
}

func (b *assembler) finish() {
	s := b.s
	populateCounts(s)
	byID := map[string]Call{}
	for _, c := range s.Calls {
		byID[c.ID] = c
	}
	for i := range s.Events {
		if c, ok := byID[s.Events[i].ID]; ok {
			s.Events[i].ReplyID = c.ReplyID
		}
	}
}

// RawPart resolves a call without dropping tool-specific result fields.
func (c Call) RawPart() json.RawMessage { return c.Raw }

func populateCounts(s *Session) {
	counts, unanswered := map[string]int{}, map[string]int{}
	for _, c := range s.Calls {
		counts[c.UserID]++
		if c.ReplyID == "" {
			unanswered[c.UserID]++
		}
	}
	user := ""
	for i := range s.Conversation {
		e := &s.Conversation[i]
		e.CallCount = len(e.CallIDs)
		if e.Role == "user" {
			user = e.ID
			n, u := counts[user], unanswered[user]
			e.TurnCallCount = &n
			e.UnansweredCallCount = &u
		}
		e.UserID = user
	}
}

// Scope identifies an execution interval without confusing repeated IDs in forks.
type Scope struct{ SessionID, ReplyID, UserID string }

func ResolveScope(sessions []Session, reply, user string) (Scope, error) {
	if reply != "" && user != "" {
		return Scope{}, fmt.Errorf("choose --reply or --user, not both")
	}
	if reply == "" && user == "" {
		return Scope{}, nil
	}
	var scope Scope
	matches := 0
	for _, s := range sessions {
		for _, e := range s.Conversation {
			if reply != "" && e.Role == "assistant" && (e.ID == reply || e.MessageID == reply) {
				matches++
				scope = Scope{SessionID: s.ID, ReplyID: e.ID}
			}
			if user != "" && e.Role == "user" && e.ID == user {
				matches++
				scope = Scope{SessionID: s.ID, UserID: e.ID}
			}
		}
	}
	if matches != 1 {
		return Scope{}, fmt.Errorf("scope resolves to %d entries; use an exact entry ID and one session", matches)
	}
	return scope, nil
}

func (s Scope) Contains(c Call) bool {
	return (s.SessionID == "" || c.SessionID == s.SessionID) && (s.ReplyID == "" || c.ReplyID == s.ReplyID) && (s.UserID == "" || c.UserID == s.UserID)
}

// Output preserves structured results, errors and metadata while excluding input.
// The original part remains accessible through RawPart.
func (c Call) Output() json.RawMessage {
	if c.Result != nil {
		raw, _ := json.Marshal(map[string]any{"content": c.Result.Content, "output": c.Result.Output, "error": c.Result.Error, "metadata": c.Result.Metadata})
		return raw
	}
	var p struct {
		State map[string]json.RawMessage `json:"state"`
	}
	if json.Unmarshal(c.Raw, &p) != nil {
		return json.RawMessage("null")
	}
	delete(p.State, "input")
	if p.State == nil {
		return json.RawMessage("null")
	}
	raw, _ := json.Marshal(p.State)
	return raw
}

// OutputText gives search and output views a readable representation of text
// blocks without mixing in command strings or JSON field names.
func (c Call) OutputText() string {
	if c.Result != nil {
		return c.Result.Text
	}
	var p struct {
		State struct {
			Content []json.RawMessage `json:"content"`
			Output  json.RawMessage   `json:"output"`
			Error   json.RawMessage   `json:"error"`
		} `json:"state"`
	}
	if json.Unmarshal(c.Raw, &p) != nil {
		return ""
	}
	var blocks []string
	for _, raw := range p.State.Content {
		var b struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &b) == nil && b.Type == "text" {
			blocks = append(blocks, b.Text)
		}
	}
	for _, raw := range []json.RawMessage{p.State.Output, p.State.Error} {
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		var text string
		if json.Unmarshal(raw, &text) != nil {
			text = string(raw)
		}
		blocks = append(blocks, text)
	}
	return strings.Join(blocks, "\n")
}
