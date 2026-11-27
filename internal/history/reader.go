package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"session-archaeologist/internal/cache"
)

// Reader pins one SQLite read snapshot for metadata and subsequent body reads.
// Catalogue cache entries contain bounded previews and references, never raw output.
type Reader struct {
	store        *Store
	tx           *sql.Tx
	ctx          context.Context
	ids          []string
	headers      []Session
	sessions     []Session
	cache        *cache.Manager
	stamp        string
	pending      map[string][]byte
	pendingBytes int64
	hasParts     bool
	closed       bool
	Stats        ReadStats
}
type ReadStats struct {
	Mode               string `json:"mode"`
	DecodedMessages    int    `json:"decoded_messages"`
	SourceBytes        int64  `json:"source_bytes_to_go"`
	CacheBytes         int64  `json:"catalogue_bytes_from_cache"`
	SnapshotChanged    bool   `json:"source_changed_during_read"`
	CacheWritesSkipped int    `json:"cache_writes_skipped"`
	CacheDecodeMisses  int    `json:"cache_decode_misses"`
}

func (s *Store) Begin(ctx context.Context, ids []string, c *cache.Manager) (*Reader, error) {
	stamp, _ := sourceStamp(s.path)
	tx, e := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return nil, e
	}
	r := &Reader{store: s, tx: tx, ctx: ctx, ids: ids, cache: c, stamp: stamp, pending: map[string][]byte{}}
	for _, id := range ids {
		var v Session
		var parent, fork, boundary sql.NullString
		e = tx.QueryRowContext(ctx, `SELECT id,coalesce(title,''),directory,parent_id,fork_session_id,fork_boundary FROM session_v2 WHERE id=?`, id).Scan(&v.ID, &v.Title, &v.Directory, &parent, &fork, &boundary)
		if e != nil {
			tx.Rollback()
			if e == sql.ErrNoRows {
				return nil, fmt.Errorf("session %s not found in %s", id, s.path)
			}
			return nil, fmt.Errorf("read OpenCode session_v2 schema: %w", e)
		}
		v.ParentID = parent.String
		v.ForkSessionID = fork.String
		if boundary.Valid {
			v.ForkBoundary, _ = json.Marshal(boundary.String)
		}
		r.headers = append(r.headers, v)
	}
	r.hasParts, e = tableExists(ctx, tx, "session_part")
	if e != nil {
		tx.Rollback()
		return nil, e
	}
	return r, nil
}

func (r *Reader) Close() {
	if r.closed {
		return
	}
	r.closed = true
	defer func() { r.pending = nil; r.pendingBytes = 0; r.sessions = nil; r.headers = nil }()
	if e := r.tx.Commit(); e != nil {
		r.tx.Rollback()
		return
	}
	if r.cache == nil || r.stamp == "" || len(r.pending) == 0 {
		return
	}
	stamp, e := sourceStamp(r.store.path)
	if e != nil || stamp != r.stamp {
		r.Stats.SnapshotChanged = true
		return
	}
	for key, b := range r.pending {
		r.cache.Put(key, r.stamp, b)
	}
}

func sourceStamp(path string) (string, error) {
	h := sha256.New()
	for _, suffix := range []string{"", "-wal"} {
		f, e := os.Open(path + suffix)
		if os.IsNotExist(e) && suffix != "" {
			fmt.Fprint(h, suffix, ":absent\n")
			continue
		}
		if e != nil {
			return "", e
		}
		info, e := f.Stat()
		if e != nil {
			f.Close()
			return "", e
		}
		fmt.Fprintf(h, "%s:%d:%d\n", suffix, info.Size(), info.ModTime().UnixNano())
		prefix := make([]byte, min(info.Size(), int64(100)))
		if _, e = io.ReadFull(f, prefix); e != nil {
			f.Close()
			return "", e
		}
		h.Write(prefix)
		if info.Size() > 100 {
			tail := make([]byte, min(info.Size()-100, int64(64)))
			if _, e = f.ReadAt(tail, info.Size()-int64(len(tail))); e != nil {
				f.Close()
				return "", e
			}
			h.Write(tail)
		}
		f.Close()
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type catalogueWire struct {
	Version      int       `json:"version"`
	Meta         Session   `json:"meta"`
	Messages     []Message `json:"messages"`
	Conversation []Entry   `json:"conversation"`
	Calls        []Call    `json:"calls"`
	Events       []Event   `json:"events"`
}

func encodeCatalogue(s Session) ([]byte, error) {
	return json.Marshal(catalogueWire{1, s, s.Messages, s.Conversation, s.Calls, s.Events})
}
func decodeCatalogue(b []byte, id, path string) (Session, error) {
	var w catalogueWire
	if e := json.Unmarshal(b, &w); e != nil {
		return Session{}, e
	}
	if w.Version != 1 || w.Meta.ID != id {
		return Session{}, fmt.Errorf("catalogue version or session mismatch")
	}
	s := w.Meta
	s.Messages = w.Messages
	s.Conversation = w.Conversation
	s.Calls = w.Calls
	s.Events = w.Events
	s.compact = true
	for i := range s.Messages {
		m := &s.Messages[i]
		if string(m.Raw) == "null" {
			m.Raw = nil
		}
		if m.Source.Database != path || m.Source.SessionID != id || len(m.Raw) > 0 {
			return Session{}, fmt.Errorf("invalid catalogue source")
		}
	}
	for _, c := range s.Calls {
		if c.Source.Database != path || c.Source.SessionID != id || len(c.Input) > 0 {
			return Session{}, fmt.Errorf("invalid catalogue call")
		}
	}
	return s, nil
}

func (r *Reader) Catalogue() ([]Session, error) {
	if r.sessions != nil {
		return r.sessions, nil
	}
	r.Stats.Mode = "catalogue"
	sessions := []Session{}
	hits := false
	for _, meta := range r.headers {
		key := cache.Key("catalogue-v1:"+r.store.path, meta.ID)
		var s Session
		loaded := false
		if r.cache != nil && r.stamp != "" {
			if b, ok := r.cache.Get(key, r.stamp); ok {
				if v, e := decodeCatalogue(b, meta.ID, r.store.path); e == nil {
					s = v
					loaded = true
					hits = true
					r.Stats.CacheBytes += int64(len(b))
				} else {
					r.Stats.CacheDecodeMisses++
				}
			}
		}
		if !loaded {
			var e error
			s, e = r.build(meta)
			if e != nil {
				return nil, e
			}
			r.stage(key, s)
		}
		sessions = append(sessions, s)
	}
	stamp, e := sourceStamp(r.store.path)
	if e != nil || stamp != r.stamp {
		r.Stats.SnapshotChanged = true
		r.pending = map[string][]byte{}
		r.pendingBytes = 0
		if hits {
			sessions = nil
			for _, meta := range r.headers {
				s, e := r.build(meta)
				if e != nil {
					return nil, e
				}
				sessions = append(sessions, s)
			}
		}
	}
	for i := range sessions {
		if e := loadCoverage(r.ctx, r.tx, &sessions[i], r.ids); e != nil {
			return nil, e
		}
	}
	r.sessions = sessions
	return sessions, nil
}
func (r *Reader) stage(key string, s Session) {
	if r.cache == nil || r.stamp == "" || r.Stats.SnapshotChanged {
		return
	}
	// Avoid allocating a huge serialization merely to discover it is oversized.
	estimate := int64(len(s.Messages))*200 + int64(len(s.Calls))*1000 + int64(len(s.Events))*600 + int64(len(s.Conversation))*700
	if estimate > r.cache.MaxEntryBytes() {
		r.cache.SkipLarge()
		return
	}
	b, e := encodeCatalogue(s)
	if e == nil && int64(len(b)) <= r.cache.MaxEntryBytes() {
		if r.pendingBytes+int64(len(b)) > r.cache.MaxEntryBytes() {
			r.Stats.CacheWritesSkipped++
			return
		}
		r.pending[key] = b
		r.pendingBytes += int64(len(b))
	} else if e == nil {
		r.cache.SkipLarge()
	}
}

func (r *Reader) build(meta Session) (Session, error) {
	s := meta
	s.compact = true
	b := assembler{s: &s}
	query := `SELECT m.id,m.type,m.seq,m.time_created,m.data,NULL,NULL FROM session_message m WHERE m.session_id=? ORDER BY m.seq,m.id`
	if r.hasParts {
		query = `SELECT m.id,m.type,m.seq,m.time_created,m.data,p.ordinal,p.data FROM session_message m LEFT JOIN session_part p ON p.message_id=m.id AND p.session_id=m.session_id WHERE m.session_id=? ORDER BY m.seq,m.id,p.ordinal`
	}
	rows, e := r.tx.QueryContext(r.ctx, query, s.ID)
	if e != nil {
		return s, e
	}
	defer rows.Close()
	var current *Message
	var parts []storedPart
	flush := func() error {
		if current == nil {
			return nil
		}
		start := len(s.Calls)
		entries := len(s.Conversation)
		if e := b.add(*current, parts); e != nil {
			return e
		}
		for i := start; i < len(s.Calls); i++ {
			c := &s.Calls[i]
			c.InputPreview = InputPreview(c.Input, 240)
			c.InputCharacters = textCharacters(string(c.Input))
			c.StoredFiles = fileOperations(*c)
			c.Inventory = inventory(c.Raw)
			c.Raw = nil
			c.Input = nil
		}
		for i := entries; i < len(s.Conversation); i++ {
			entry := &s.Conversation[i]
			entry.TextCharacters = textCharacters(entry.Text)
			if entry.Role != "compaction" && entry.TextCharacters > 240 {
				entry.Text = Preview(entry.Text, 240)
				entry.TextDeferred = true
			}
		}
		if current.Type == "user" {
			var obj struct {
				Files []json.RawMessage `json:"files"`
			}
			_ = json.Unmarshal(current.Raw, &obj)
			current.Attachments = len(obj.Files)
		}
		current.Raw = nil
		s.Messages = append(s.Messages, *current)
		return nil
	}
	for rows.Next() {
		var m Message
		var raw string
		var ordinal sql.NullInt64
		var partRaw sql.NullString
		if e = rows.Scan(&m.ID, &m.Type, &m.Seq, &m.Created, &raw, &ordinal, &partRaw); e != nil {
			return s, e
		}
		if current == nil || current.ID != m.ID {
			if e = flush(); e != nil {
				return s, e
			}
			m.Raw = json.RawMessage(raw)
			m.Source = Source{Database: r.store.path, Table: "session_message", SessionID: s.ID, MessageID: m.ID, Seq: m.Seq}
			current = &m
			parts = nil
			r.Stats.DecodedMessages++
		}
		r.Stats.SourceBytes += int64(len(raw))
		if ordinal.Valid && partRaw.Valid {
			parts = append(parts, storedPart{int(ordinal.Int64), json.RawMessage(partRaw.String)})
			r.Stats.SourceBytes += int64(len(partRaw.String))
		}
	}
	if e = rows.Err(); e != nil {
		return s, e
	}
	if e = flush(); e != nil {
		return s, e
	}
	b.finish()
	for i := range s.Conversation {
		s.Conversation[i].CallIDs = nil
	}
	return s, nil
}

func inventory(raw json.RawMessage) json.RawMessage {
	var p struct {
		State struct {
			Metadata map[string]json.RawMessage `json:"metadata"`
			Content  []struct {
				Type string `json:"type"`
			} `json:"content"`
		} `json:"state"`
	}
	_ = json.Unmarshal(raw, &p)
	metadata := map[string]json.RawMessage{}
	for _, k := range []string{"sessionId", "sessionID", "session_id", "childSessionID", "child_session_id", "outputPath", "output_path", "outputFile", "output_file"} {
		if v, ok := p.State.Metadata[k]; ok {
			var s string
			if json.Unmarshal(v, &s) == nil {
				metadata[k] = v
			}
		}
	}
	types := []map[string]string{}
	for _, c := range p.State.Content {
		if c.Type != "text" {
			types = append(types, map[string]string{"type": c.Type})
		}
	}
	b, _ := json.Marshal(map[string]any{"state": map[string]any{"metadata": metadata, "content": types}})
	return b
}

func (r *Reader) message(sid, id string) (Message, bool, error) {
	var m Message
	var raw string
	e := r.tx.QueryRowContext(r.ctx, `SELECT id,type,seq,time_created,data FROM session_message WHERE session_id=? AND id=?`, sid, id).Scan(&m.ID, &m.Type, &m.Seq, &m.Created, &raw)
	if e == sql.ErrNoRows {
		return m, false, nil
	}
	if e != nil {
		return m, false, e
	}
	m.Raw = json.RawMessage(raw)
	m.Source = Source{Database: r.store.path, Table: "session_message", SessionID: sid, MessageID: id, Seq: m.Seq}
	r.Stats.DecodedMessages++
	r.Stats.SourceBytes += int64(len(raw))
	return m, true, nil
}
func splitID(id string) (string, int, bool) {
	i := strings.LastIndex(id, "@")
	if i < 1 {
		return "", 0, false
	}
	n, e := strconv.Atoi(id[i+1:])
	return id[:i], n, e == nil && n >= 0
}

func (r *Reader) Selected(command, messageID, callID string) ([]Session, error) {
	r.Stats.Mode = "selected_record"
	out := append([]Session(nil), r.headers...)
	if command == "message" {
		for i := range out {
			m, ok, e := r.message(out[i].ID, messageID)
			if e != nil {
				return nil, e
			}
			if ok {
				out[i].Messages = []Message{m}
			}
		}
		return out, nil
	}
	mid, ordinal, exact := splitID(callID)
	if !exact {
		ss, e := r.Catalogue()
		if e != nil {
			return nil, e
		}
		out = append([]Session(nil), ss...)
		for i := range out {
			var found []Call
			for _, c := range out[i].Calls {
				if c.NativeID == callID {
					if e = r.HydrateCall(&c, false); e != nil {
						return nil, e
					}
					found = append(found, c)
				}
			}
			out[i].Calls = found
		}
		return out, nil
	}
	for i := range out {
		m, ok, e := r.message(out[i].ID, mid)
		if e != nil {
			return nil, e
		}
		if !ok {
			continue
		}
		var env envelope
		if e = json.Unmarshal(m.Raw, &env); e != nil {
			return nil, e
		}
		var raw json.RawMessage
		src := m.Source
		if len(env.Content) > 0 {
			if ordinal >= len(env.Content) {
				continue
			}
			raw = env.Content[ordinal]
			src.Pointer = fmt.Sprintf("/content/%d", ordinal)
		} else if r.hasParts {
			var data string
			e = r.tx.QueryRowContext(r.ctx, `SELECT data FROM session_part WHERE session_id=? AND message_id=? AND ordinal=?`, out[i].ID, mid, ordinal).Scan(&data)
			if e == sql.ErrNoRows {
				continue
			}
			if e != nil {
				return nil, e
			}
			raw = json.RawMessage(data)
			src.Table = "session_part"
			n := ordinal
			src.Ordinal = &n
			r.Stats.SourceBytes += int64(len(data))
		} else {
			continue
		}
		var p part
		if e = json.Unmarshal(raw, &p); e != nil {
			return nil, e
		}
		if p.Type != "tool" {
			continue
		}
		c := Call{ID: callID, SessionID: out[i].ID, MessageID: mid, NativeID: p.ID, Input: p.State.Input, Raw: raw, Source: src, Status: p.State.Status, Tool: p.Name}
		if c.NativeID == "" {
			c.NativeID = p.CallID
		}
		if c.Tool == "" {
			c.Tool = p.Tool
		}
		if len(c.Input) == 0 {
			c.Input = json.RawMessage("null")
		}
		out[i].Calls = []Call{c}
	}
	return out, nil
}

func (r *Reader) HydrateEntries(entries []Entry, calls []Call, includeIDs bool) error {
	for i := range entries {
		e := &entries[i]
		if includeIDs {
			e.CallIDs = []string{}
			for _, c := range calls {
				if c.SessionID == e.SessionID && c.ReplyID == e.ID {
					e.CallIDs = append(e.CallIDs, c.ID)
				}
			}
		}
		if !e.TextDeferred {
			continue
		}
		var text sql.NullString
		path := "$.text"
		if e.Source.Table == "session_part" {
			if e.Source.Ordinal == nil {
				return fmt.Errorf("part ordinal missing")
			}
			if err := r.tx.QueryRowContext(r.ctx, `SELECT json_extract(data,'$.text') FROM session_part WHERE session_id=? AND message_id=? AND ordinal=?`, e.SessionID, e.MessageID, *e.Source.Ordinal).Scan(&text); err != nil {
				return err
			}
		} else {
			if strings.HasPrefix(e.Source.Pointer, "/content/") {
				_, n, ok := splitID(e.ID)
				if !ok {
					return fmt.Errorf("invalid entry ID")
				}
				path = fmt.Sprintf("$.content[%d].text", n)
			}
			if err := r.tx.QueryRowContext(r.ctx, `SELECT json_extract(data,?) FROM session_message WHERE session_id=? AND id=?`, path, e.SessionID, e.MessageID).Scan(&text); err != nil {
				return err
			}
		}
		e.Text = text.String
		e.TextDeferred = false
		r.Stats.SourceBytes += int64(len(text.String))
	}
	return nil
}

func (r *Reader) HydrateCall(c *Call, inputOnly bool) error {
	if inputOnly {
		var data sql.NullString
		var e error
		if c.Source.Table == "session_part" {
			if c.Source.Ordinal == nil {
				return fmt.Errorf("part ordinal missing")
			}
			e = r.tx.QueryRowContext(r.ctx, `SELECT data -> '$.state.input' FROM session_part WHERE session_id=? AND message_id=? AND ordinal=?`, c.SessionID, c.MessageID, *c.Source.Ordinal).Scan(&data)
		} else {
			_, n, ok := splitID(c.ID)
			if !ok {
				return fmt.Errorf("invalid call ID")
			}
			path := fmt.Sprintf("$.content[%d].state.input", n)
			e = r.tx.QueryRowContext(r.ctx, `SELECT data -> ? FROM session_message WHERE session_id=? AND id=?`, path, c.SessionID, c.MessageID).Scan(&data)
		}
		if e != nil {
			return e
		}
		if data.Valid {
			c.Input = json.RawMessage(data.String)
			r.Stats.SourceBytes += int64(len(data.String))
		} else {
			c.Input = json.RawMessage("null")
		}
		return nil
	}
	if c.Source.Table == "session_part" {
		if c.Source.Ordinal == nil {
			return fmt.Errorf("part ordinal missing")
		}
		var raw string
		if e := r.tx.QueryRowContext(r.ctx, `SELECT data FROM session_part WHERE session_id=? AND message_id=? AND ordinal=?`, c.SessionID, c.MessageID, *c.Source.Ordinal).Scan(&raw); e != nil {
			return e
		}
		c.Raw = json.RawMessage(raw)
		r.Stats.SourceBytes += int64(len(raw))
	} else {
		m, ok, e := r.message(c.SessionID, c.MessageID)
		if e != nil {
			return e
		}
		if !ok {
			return fmt.Errorf("source message missing")
		}
		var env envelope
		if e = json.Unmarshal(m.Raw, &env); e != nil {
			return e
		}
		_, n, ok := splitID(c.ID)
		if !ok || n >= len(env.Content) {
			return fmt.Errorf("source call missing")
		}
		c.Raw = env.Content[n]
	}
	var p part
	if e := json.Unmarshal(c.Raw, &p); e != nil {
		return e
	}
	c.Input = p.State.Input
	if len(c.Input) == 0 {
		c.Input = json.RawMessage("null")
	}
	return nil
}

func (r *Reader) ForEachMessage(sid, typ, id string, visit func(Message) error) error {
	rows, e := r.tx.QueryContext(r.ctx, `SELECT id,type,seq,time_created,data FROM session_message WHERE session_id=? AND (?='' OR type=?) AND (?='' OR id=?) ORDER BY seq,id`, sid, typ, typ, id, id)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var m Message
		var raw string
		if e = rows.Scan(&m.ID, &m.Type, &m.Seq, &m.Created, &raw); e != nil {
			return e
		}
		m.Raw = json.RawMessage(raw)
		m.Source = Source{Database: r.store.path, Table: "session_message", SessionID: sid, MessageID: m.ID, Seq: m.Seq}
		r.Stats.SourceBytes += int64(len(raw))
		r.Stats.DecodedMessages++
		if e = visit(m); e != nil {
			return e
		}
	}
	return rows.Err()
}

func (r *Reader) ForEachCall(calls []Call, inputOnly bool, visit func(Call) error) error {
	// Calls from one message share one raw read; release it when moving on.
	last := ""
	var content []json.RawMessage
	for _, c := range calls {
		if inputOnly {
			if e := r.HydrateCall(&c, true); e != nil {
				return e
			}
		} else if c.Source.Table == "session_part" {
			if e := r.HydrateCall(&c, false); e != nil {
				return e
			}
		} else {
			key := c.SessionID + "\x00" + c.MessageID
			if key != last {
				m, ok, e := r.message(c.SessionID, c.MessageID)
				if e != nil {
					return e
				}
				if !ok {
					return fmt.Errorf("source message missing")
				}
				var env envelope
				if e = json.Unmarshal(m.Raw, &env); e != nil {
					return e
				}
				content = env.Content
				last = key
			}
			_, n, ok := splitID(c.ID)
			if !ok || n >= len(content) {
				return fmt.Errorf("source call missing")
			}
			c.Raw = content[n]
			var p part
			if e := json.Unmarshal(c.Raw, &p); e != nil {
				return e
			}
			c.Input = p.State.Input
		}
		if e := visit(c); e != nil {
			return e
		}
	}
	return nil
}
