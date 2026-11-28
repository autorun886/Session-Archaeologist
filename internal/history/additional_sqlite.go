package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func additionalDB(p, base string) string {
	if info, e := os.Stat(base); e == nil && info.Mode().IsRegular() {
		return base
	}
	switch p {
	case "hermes":
		return filepath.Join(base, "state.db")
	case "mcode":
		return filepath.Join(base, "v2", "sqlite", "runtime-state.sqlite")
	case "zcode":
		return filepath.Join(base, "cli", "db", "db.sqlite")
	}
	return ""
}
func isNativeDB(ref SessionRef) bool {
	ext := strings.ToLower(filepath.Ext(ref.File))
	return (ref.Provider == "hermes" || ref.Provider == "mcode" || ref.Provider == "zcode" || ref.Provider == "agy") && (ext == ".db" || ext == ".sqlite")
}
func nativeSessionSQL(p string) string {
	switch p {
	case "agy":
		return `SELECT * FROM conversation_summaries`
	case "hermes":
		return `SELECT * FROM sessions`
	case "mcode":
		return `SELECT * FROM local_runtime_sessions WHERE visibility <> 'hidden' AND archived=0 AND parent_session_id IS NULL AND session_kind NOT IN ('peek','channel','cron')`
	case "zcode":
		return `SELECT * FROM session WHERE time_deleted IS NULL AND ((parent_id IS NULL AND task_type='interactive') OR task_type IN ('fork','workflow_parent'))`
	}
	return ""
}
func rowObject(rows *sql.Rows) (map[string]json.RawMessage, error) {
	cols, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if e = rows.Scan(ptrs...); e != nil {
		return nil, e
	}
	obj := map[string]json.RawMessage{}
	for i, v := range vals {
		if b, ok := v.([]byte); ok {
			v = string(b)
		}
		obj[cols[i]], e = json.Marshal(v)
		if e != nil {
			return nil, e
		}
	}
	return obj, nil
}
func nativeMeta(ref SessionRef, obj map[string]json.RawMessage) DiscoveredSession {
	v := DiscoveredSession{SessionID: Qualified(ref.Provider, ref.ID), Provider: ref.Provider, File: ref.File, Title: firstString(obj, "title", "name"), Directory: firstString(obj, "workspace_dir", "directory", "cwd")}
	for _, key := range []string{"updated_at_ms", "time_updated", "updated_at", "last_active"} {
		if raw := obj[key]; len(raw) > 0 && string(raw) != "null" {
			json.Unmarshal(raw, &v.Modified)
			if ref.Provider == "hermes" {
				v.Modified = nativeTime(raw)
			}
			break
		}
	}
	if v.Title == "" {
		v.Title = ref.ID
	}
	v.Title = Preview(v.Title, 160)
	return v
}
func walkNativeDB(ctx context.Context, p, path string, visit func(SessionRef) error) error {
	s, e := Open(path)
	if e != nil {
		return e
	}
	defer s.Close()
	rows, e := s.db.QueryContext(ctx, nativeSessionSQL(p))
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		obj, e := rowObject(rows)
		if e != nil {
			return e
		}
		id := firstString(obj, "session_id", "id", "conversation_id")
		if !opaqueIDPattern.MatchString(id) {
			continue
		}
		if e = visit(SessionRef{p, id, path}); e != nil {
			return e
		}
	}
	return rows.Err()
}
func nativeDBMetadata(ctx context.Context, ref SessionRef) (DiscoveredSession, error) {
	s, e := Open(ref.File)
	if e != nil {
		return DiscoveredSession{}, e
	}
	defer s.Close()
	key := "id"
	if ref.Provider == "agy" {
		key = "conversation_id"
	}
	if ref.Provider == "mcode" {
		key = "session_id"
	}
	rows, e := s.db.QueryContext(ctx, `SELECT * FROM (`+nativeSessionSQL(ref.Provider)+`) WHERE `+key+`=?`, ref.ID)
	if e != nil {
		return DiscoveredSession{}, e
	}
	defer rows.Close()
	if !rows.Next() {
		return DiscoveredSession{}, fmt.Errorf("%s session not found", Qualified(ref.Provider, ref.ID))
	}
	obj, e := rowObject(rows)
	if e != nil {
		return DiscoveredSession{}, e
	}
	return nativeMeta(ref, obj), nil
}
func (n *nativeReader) attachNativeDB() error {
	s, e := Open(n.ref.File)
	if e != nil {
		return e
	}
	tx, e := s.db.BeginTx(n.ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		s.Close()
		return e
	}
	n.closeStore = func() { tx.Rollback(); s.Close() }
	key, table := "id", "sessions"
	if n.ref.Provider == "agy" {
		key, table = "conversation_id", "conversation_summaries"
	}
	if n.ref.Provider == "mcode" {
		key, table = "session_id", "local_runtime_sessions"
	}
	if n.ref.Provider == "zcode" {
		table = "session"
	}
	metaRows, e := tx.QueryContext(n.ctx, `SELECT * FROM `+table+` WHERE `+key+`=?`, n.ref.ID)
	if e != nil {
		return e
	}
	if !metaRows.Next() {
		metaRows.Close()
		return fmt.Errorf("native session not found")
	}
	metaObj, e := rowObject(metaRows)
	metaRows.Close()
	if e != nil {
		return e
	}
	meta := nativeMeta(n.ref, metaObj)
	if stamp, e := sourceStamp(n.ref.File); e != nil || stamp != n.stamp {
		n.stamp = ""
	}
	// Only allow fixed native tables and always bind both row and session IDs.
	query := func(src Source) (json.RawMessage, error) {
		if src.Database != n.ref.File {
			return nil, fmt.Errorf("native database locator mismatch")
		}
		var q string
		var args []any
		switch n.ref.Provider + ":" + src.Table {
		case "hermes:messages":
			q = `SELECT * FROM messages WHERE id=? AND session_id=?`
			args = []any{src.RecordKey, n.ref.ID}
		case "mcode:local_runtime_message_rows":
			q = `SELECT data_json FROM local_runtime_message_rows WHERE id=? AND session_id=?`
			args = []any{src.RecordKey, n.ref.ID}
		case "mcode:local_runtime_messages":
			q = `SELECT display_messages_json FROM local_runtime_messages WHERE session_id=?`
			args = []any{n.ref.ID}
		case "zcode:message":
			q = `SELECT data FROM message WHERE id=? AND session_id=?`
			args = []any{src.RecordKey, n.ref.ID}
		case "zcode:part":
			q = `SELECT data FROM part WHERE id=? AND session_id=?`
			args = []any{src.RecordKey, n.ref.ID}
		default:
			return nil, fmt.Errorf("unsupported native row locator")
		}
		rows, e := tx.QueryContext(n.ctx, q, args...)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		if !rows.Next() {
			return nil, fmt.Errorf("native row missing")
		}
		var raw json.RawMessage
		if n.ref.Provider == "hermes" {
			obj, e := rowObject(rows)
			if e != nil {
				return nil, e
			}
			raw, e = json.Marshal(obj)
			if e != nil {
				return nil, e
			}
		} else {
			var data []byte
			if e = rows.Scan(&data); e != nil {
				return nil, e
			}
			raw = json.RawMessage(data)
		}
		n.stats.SourceBytes += int64(len(raw))
		n.stats.DecodedMessages++
		if src.RecordPointer != "" {
			raw, e = pointer(raw, src.RecordPointer)
			if e != nil {
				return nil, e
			}
		}
		return nativePointer(raw, src.Pointer)
	}
	n.readRecord = query
	n.scanStore = func(b *logBuilder) error {
		b.s.Title = meta.Title
		b.s.Directory = meta.Directory
		if n.ref.Provider == "agy" {
			n.note(b, "metadata_only", "Antigravity index exists but no transcript_full.jsonl was found. Binary trajectories are not decoded; dialogue and tools are unavailable for this source.", Source{Provider: "agy", Database: n.ref.File, Table: "conversation_summaries", RecordKey: n.ref.ID, SessionID: b.s.ID})
			return nil
		}
		if n.ref.Provider == "zcode" {
			return n.scanZcode(tx, b)
		}
		q, table := `SELECT id,role FROM messages WHERE session_id=? ORDER BY id`, "messages"
		legacy := false
		if n.ref.Provider == "mcode" {
			var migrated int
			e := tx.QueryRowContext(n.ctx, `SELECT COUNT(*) FROM local_runtime_message_row_migrations WHERE session_id=?`, n.ref.ID).Scan(&migrated)
			if e != nil {
				return e
			}
			if migrated > 0 {
				q, table = `SELECT id,role FROM local_runtime_message_rows WHERE session_id=? ORDER BY id`, "local_runtime_message_rows"
			} else {
				q, table = `SELECT json_each.key,json_extract(json_each.value,'$.role') FROM local_runtime_messages,json_each(display_messages_json) WHERE session_id=? ORDER BY json_each.key`, "local_runtime_messages"
				legacy = true
			}
		}
		rows, e := tx.QueryContext(n.ctx, q, n.ref.ID)
		if e != nil {
			return e
		}
		type loc struct{ id, role string }
		list := []loc{}
		for rows.Next() {
			var l loc
			if e = rows.Scan(&l.id, &l.role); e != nil {
				rows.Close()
				return e
			}
			list = append(list, l)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		for i, l := range list {
			src := Source{Provider: n.ref.Provider, Database: n.ref.File, File: n.ref.File, Table: table, RecordKey: l.id, SessionID: b.s.ID, Seq: int64(i + 1)}
			if legacy {
				src.RecordPointer = "/" + l.id
			}
			raw, e := query(src)
			if e != nil {
				return e
			}
			var obj map[string]json.RawMessage
			if e = json.Unmarshal(raw, &obj); e != nil {
				return e
			}
			if n.ref.Provider == "hermes" {
				for _, field := range []string{"tool_calls", "content"} {
					var text string
					if json.Unmarshal(obj[field], &text) == nil {
						structured := field == "tool_calls" || strings.HasPrefix(text, "\x00json:")
						if strings.HasPrefix(text, "\x00json:") {
							text = strings.TrimPrefix(text, "\x00json:")
						}
						if structured && json.Valid([]byte(text)) {
							obj[field] = json.RawMessage(text)
						}
					}
				}
			}
			if rawField(obj, "role") == "" {
				obj["role"], _ = json.Marshal(l.role)
			}
			obj["id"], _ = json.Marshal(l.id)
			if e = n.decodeAdditional(b, obj, raw, src); e != nil {
				return e
			}
		}
		return nil
	}
	return nil
}
func nativePointer(raw json.RawMessage, path string) (json.RawMessage, error) {
	if path == "" {
		return raw, nil
	}
	for _, key := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			if strings.HasPrefix(text, "\x00json:") {
				text = strings.TrimPrefix(text, "\x00json:")
			}
			if json.Valid([]byte(text)) {
				raw = json.RawMessage(text)
			}
		}
		value, e := pointer(raw, "/"+key)
		if e != nil {
			return nil, e
		}
		raw = value
	}
	return raw, nil
}
func (n *nativeReader) scanZcode(tx *sql.Tx, b *logBuilder) error {
	rows, e := tx.QueryContext(n.ctx, `SELECT id,data FROM message WHERE session_id=? ORDER BY sequence`, n.ref.ID)
	if e != nil {
		return e
	}
	type msg struct {
		id  string
		raw json.RawMessage
	}
	messages := []msg{}
	for rows.Next() {
		var m msg
		var data []byte
		if e = rows.Scan(&m.id, &data); e != nil {
			rows.Close()
			return e
		}
		m.raw = json.RawMessage(data)
		messages = append(messages, m)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	var seq int64
	for _, v := range messages {
		var obj map[string]json.RawMessage
		if e = json.Unmarshal(v.raw, &obj); e != nil {
			return e
		}
		seq++
		src := Source{Provider: "zcode", Database: n.ref.File, File: n.ref.File, Table: "message", RecordKey: v.id, SessionID: b.s.ID, Seq: seq}
		m := n.message(b, v.raw, src, v.id, rawField(obj, "role"), 0)
		parts, e := tx.QueryContext(n.ctx, `SELECT id,data FROM part WHERE session_id=? AND message_id=? ORDER BY sequence`, n.ref.ID, v.id)
		if e != nil {
			return e
		}
		list := []msg{}
		for parts.Next() {
			var v msg
			var data []byte
			if e = parts.Scan(&v.id, &data); e != nil {
				parts.Close()
				return e
			}
			v.raw = json.RawMessage(data)
			list = append(list, v)
		}
		e = parts.Err()
		parts.Close()
		if e != nil {
			return e
		}
		for i, v := range list {
			var part map[string]json.RawMessage
			if e = json.Unmarshal(v.raw, &part); e != nil {
				return e
			}
			source := src
			source.Table = "part"
			source.RecordKey = v.id
			switch rawField(part, "type") {
			case "text":
				b.entry(m, m.ID+"@"+strconv.Itoa(i), rawField(obj, "role"), nativeText(part["text"]), withPointer(source, "/text"))
			case "tool":
				var state map[string]json.RawMessage
				json.Unmarshal(part["state"], &state)
				id := rawField(part, "callID")
				n.call(b, m, id, rawField(part, "tool"), "/state/input", state["input"], source, statusNative(rawField(state, "status")))
				key := "output"
				if len(state[key]) == 0 {
					key = "error"
				}
				if len(state[key]) > 0 {
					n.result(b, m, id, withPointer(source, "/state/"+key), rawField(state, "status") == "error")
					n.outcome(b, id, state[key])
				}
			default:
				b.event(m, v.id, rawField(part, "type"), rawField(part, "type"), source)
			}
		}
	}
	return nil
}
