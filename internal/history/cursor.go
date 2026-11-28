package history

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func cursorDatabase(base string) string {
	if info, e := os.Stat(base); e == nil && info.Mode().IsRegular() {
		abs, _ := filepath.Abs(base)
		return abs
	}
	for _, path := range []string{filepath.Join(base, "globalStorage", "state.vscdb"), filepath.Join(base, "User", "globalStorage", "state.vscdb"), filepath.Join(base, "state.vscdb")} {
		if _, e := os.Stat(path); e == nil {
			abs, _ := filepath.Abs(path)
			return abs
		}
	}
	return ""
}
func walkCursor(ctx context.Context, base string, visit func(SessionRef) error, warn func(string, error)) error {
	if path := cursorDatabase(base); path != "" {
		s, e := Open(path)
		if e != nil {
			warn(path, e)
		} else {
			rows, e := s.db.QueryContext(ctx, `SELECT key FROM cursorDiskKV WHERE key >= 'composerData:' AND key < 'composerData;' ORDER BY key`)
			if e != nil {
				warn(path, e)
			} else {
				for rows.Next() {
					var key string
					if e = rows.Scan(&key); e != nil {
						break
					}
					id := strings.TrimPrefix(key, "composerData:")
					if opaqueIDPattern.MatchString(id) {
						if e = visit(SessionRef{"cursor", id, path}); e != nil {
							break
						}
					}
				}
				if e == nil {
					e = rows.Err()
				}
				rows.Close()
			}
			s.Close()
			if e != nil {
				return e
			}
		}
	}
	// Cursor's exported agent transcripts are a separate source, never mixed into
	// a database conversation. Explicit mappings disambiguate duplicate sessions.
	transcripts := base
	if base == DefaultCursorRoot() {
		home, _ := os.UserHomeDir()
		transcripts = filepath.Join(home, ".cursor", "projects")
	}
	if _, e := os.Stat(transcripts); os.IsNotExist(e) {
		return nil
	}
	return filepath.WalkDir(transcripts, func(path string, d fs.DirEntry, e error) error {
		if x := ctx.Err(); x != nil {
			return x
		}
		if e != nil {
			warn(path, e)
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.Contains(filepath.ToSlash(path), "/agent-transcripts/") || !(strings.HasSuffix(d.Name(), ".jsonl") || strings.HasSuffix(d.Name(), ".txt")) {
			return nil
		}
		r, ok, e := detectExtended(path)
		if e != nil {
			warn(path, e)
			return nil
		}
		if ok {
			return visit(r)
		}
		return nil
	})
}

func cursorMetadata(ctx context.Context, ref SessionRef) (DiscoveredSession, error) {
	s, e := Open(ref.File)
	if e != nil {
		return DiscoveredSession{}, e
	}
	defer s.Close()
	var raw []byte
	if e = s.db.QueryRowContext(ctx, `SELECT value FROM cursorDiskKV WHERE key=?`, "composerData:"+ref.ID).Scan(&raw); e != nil {
		return DiscoveredSession{}, e
	}
	var meta struct {
		ComposerID, Name, Title, WorkspaceProjectDir string
		CreatedAt, LastUpdatedAt                     int64
		FullConversationHeadersOnly                  []struct{ BubbleID string }
	}
	if e = json.Unmarshal(raw, &meta); e != nil {
		return DiscoveredSession{}, e
	}
	if meta.ComposerID != "" && meta.ComposerID != ref.ID {
		return DiscoveredSession{}, fmt.Errorf("Cursor composer ID mismatch")
	}
	title := meta.Name
	if title == "" {
		title = meta.Title
	}
	if title == "" {
		title = ref.ID
	}
	if len(meta.FullConversationHeadersOnly) > 0 && (meta.WorkspaceProjectDir == "" || title == ref.ID) {
		var directory, text sql.NullString
		key := "bubbleId:" + ref.ID + ":" + meta.FullConversationHeadersOnly[0].BubbleID
		if e := s.db.QueryRowContext(ctx, `SELECT json_extract(value,'$.workspaceProjectDir'),substr(json_extract(value,'$.text'),1,160) FROM cursorDiskKV WHERE key=?`, key).Scan(&directory, &text); e == nil {
			if meta.WorkspaceProjectDir == "" {
				meta.WorkspaceProjectDir = directory.String
			}
			if title == ref.ID && text.String != "" {
				title = text.String
			}
		}
	}
	modified := meta.LastUpdatedAt
	if modified == 0 {
		modified = meta.CreatedAt
	}
	return DiscoveredSession{SessionID: Qualified("cursor", ref.ID), Provider: "cursor", File: ref.File, Title: Preview(title, 160), Directory: meta.WorkspaceProjectDir, Modified: modified}, nil
}
func CursorSessionMetadata(ctx context.Context, ref SessionRef) (DiscoveredSession, error) {
	return cursorMetadata(ctx, ref)
}

func (n *nativeReader) attachCursor() error {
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
	var pinned string
	if e = tx.QueryRowContext(n.ctx, `SELECT key FROM cursorDiskKV WHERE key=?`, "composerData:"+n.ref.ID).Scan(&pinned); e != nil {
		return e
	}
	if stamp, e := sourceStamp(n.ref.File); e != nil || stamp != n.stamp {
		n.stamp = ""
	}
	n.readRecord = func(src Source) (json.RawMessage, error) {
		if src.Database != n.ref.File || src.Table != "cursorDiskKV" || src.RecordKey != "composerData:"+n.ref.ID && !strings.HasPrefix(src.RecordKey, "bubbleId:"+n.ref.ID+":") {
			return nil, fmt.Errorf("invalid Cursor source locator")
		}
		var raw []byte
		if e := tx.QueryRowContext(n.ctx, `SELECT value FROM cursorDiskKV WHERE key=?`, src.RecordKey).Scan(&raw); e != nil {
			return nil, e
		}
		n.stats.SourceBytes += int64(len(raw))
		n.stats.DecodedMessages++
		if !json.Valid(raw) {
			return nil, fmt.Errorf("Cursor record is not JSON")
		}
		return pointer(raw, src.Pointer)
	}
	return nil
}

func (n *nativeReader) scanCursor(b *logBuilder) error {
	source := Source{Provider: "cursor", File: n.ref.File, Database: n.ref.File, Table: "cursorDiskKV", RecordKey: "composerData:" + n.ref.ID, SessionID: b.s.ID}
	raw, e := n.read(source)
	if e != nil {
		return e
	}
	var meta struct {
		ComposerID, Name, Title, WorkspaceProjectDir string
		FullConversationHeadersOnly                  []struct{ BubbleID string }
		Conversation                                 []json.RawMessage
		SubComposerIDs                               []string
	}
	if e = json.Unmarshal(raw, &meta); e != nil {
		return e
	}
	if meta.ComposerID != "" && meta.ComposerID != n.ref.ID {
		return fmt.Errorf("Cursor composer ID mismatch")
	}
	b.s.Title = meta.Name
	if b.s.Title == "" {
		b.s.Title = meta.Title
	}
	if b.s.Title == "" {
		b.s.Title = n.ref.ID
	}
	b.s.Directory = meta.WorkspaceProjectDir
	for i, h := range meta.FullConversationHeadersOnly {
		src := source
		src.RecordKey = "bubbleId:" + n.ref.ID + ":" + h.BubbleID
		src.Seq = int64(i)
		raw, e := n.read(src)
		if e == sql.ErrNoRows {
			n.note(b, "missing_bubble", "Referenced Cursor bubble is absent: "+h.BubbleID, src)
			continue
		}
		if e != nil {
			return e
		}
		if e = n.decode(b, raw, src); e != nil {
			return e
		}
	}
	if len(meta.FullConversationHeadersOnly) == 0 {
		for i, raw := range meta.Conversation {
			src := source
			src.Pointer = fmt.Sprintf("/conversation/%d", i)
			src.Seq = int64(i)
			if e = n.decode(b, raw, src); e != nil {
				return e
			}
		}
	}
	for _, id := range meta.SubComposerIDs {
		b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "related_session", ID: Qualified("cursor", id), Detail: "Cursor child composer; select it explicitly"})
		b.s.Coverage.Summary.UnselectedRelatedSessions++
	}
	if len(meta.FullConversationHeadersOnly) == 0 && len(meta.Conversation) == 0 {
		n.note(b, "empty_composer", "Composer shell contains no message references. This can be an empty draft or an unsupported Cursor storage revision.", source)
	}
	return nil
}

func (n *nativeReader) attachCursorText() {
	n.readRecord = func(src Source) (json.RawMessage, error) {
		if src.File != n.ref.File || src.ByteOffset < 0 || src.ByteLength < 0 || src.ByteOffset+src.ByteLength > n.size {
			return nil, fmt.Errorf("invalid Cursor text range")
		}
		if e := n.ctx.Err(); e != nil {
			return nil, e
		}
		if e := n.snapshotOK(); e != nil {
			return nil, e
		}
		data := make([]byte, src.ByteLength)
		if _, e := n.file.ReadAt(data, src.ByteOffset); e != nil {
			return nil, e
		}
		n.stats.SourceBytes += int64(len(data))
		return json.Marshal(string(data))
	}
}
func (n *nativeReader) scanCursorText(b *logBuilder) error {
	n.attachCursorText()
	r := bufio.NewReader(io.NewSectionReader(n.file, 0, n.size))
	role := ""
	offset, start, seq := int64(0), int64(0), int64(0)
	preview := ""
	characters := 0
	flush := func(end int64) {
		if role == "" || end <= start {
			return
		}
		src := Source{Provider: "cursor", File: n.ref.File, SessionID: b.s.ID, Seq: seq, ByteOffset: start, ByteLength: end - start}
		m := n.message(b, nil, src, "", role, 0)
		b.entry(m, m.ID, role, preview, m.Source)
		v := &b.s.Conversation[len(b.s.Conversation)-1]
		v.TextCharacters = characters
		v.TextDeferred = characters > textCharacters(preview)
		seq++
	}
	for {
		if e := n.ctx.Err(); e != nil {
			return e
		}
		line, e := r.ReadBytes('\n')
		marker := strings.TrimSpace(string(line))
		if marker == "user:" || marker == "assistant:" {
			flush(offset)
			role = strings.TrimSuffix(marker, ":")
			start = offset + int64(len(line))
			preview = ""
			characters = 0
		} else if role != "" {
			characters += textCharacters(string(line))
			if textCharacters(preview) < 240 {
				preview = Preview(preview+string(line), 240)
			}
		}
		offset += int64(len(line))
		n.stats.SourceBytes += int64(len(line))
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	flush(offset)
	b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "plain_text_transcript", Detail: "Role-delimited Cursor transcript. Tool annotations remain literal text; structured calls/results are not inferred. Prefer the SQLite source when available."})
	return nil
}
