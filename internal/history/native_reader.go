package history

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"session-archaeologist/internal/cache"
)

// nativeReader shares the original-record loader and compact metadata cache across
// newer providers. Provider decoders only describe source locations and semantics.
type nativeReader struct {
	*LogReader
	closeStore func()
	scanStore  func(*logBuilder) error
	agyPending []string
	kimiHuman  bool
}

func openNative(ctx context.Context, ref SessionRef, c *cache.Manager) (Access, error) {
	r, e := OpenLog(ctx, ref, c)
	if e != nil {
		return nil, e
	}
	n := &nativeReader{LogReader: r}
	if isAdditional(ref.Provider) {
		if e = n.attachAdditional(); e != nil {
			n.Close()
			return nil, e
		}
	}
	if ref.Provider == "cursor" && strings.EqualFold(filepath.Ext(ref.File), ".txt") {
		n.attachCursorText()
	}
	if ref.Provider == "cursor" && strings.Contains(strings.ToLower(ref.File), ".vscdb") {
		if e = n.attachCursor(); e != nil {
			n.Close()
			return nil, e
		}
	}
	if e = n.load(); e != nil {
		n.Close()
		return nil, e
	}
	return n, nil
}
func (n *nativeReader) Close() {
	if n.closeStore != nil {
		n.closeStore()
		n.closeStore = nil
	}
	n.LogReader.Close()
}
func (n *nativeReader) load() error {
	r := n.LogReader
	r.stats.Mode = "native_" + r.ref.Provider
	key := cache.Key("native-v2:"+r.ref.Provider+":"+r.ref.File, r.ref.ID)
	stamp := r.stamp + ":native-2"
	if r.cache != nil && r.stamp != "" {
		if data, ok := r.cache.Get(key, stamp); ok {
			var w logWire
			if json.Unmarshal(data, &w) == nil && w.Version == 1 && w.Catalogue.Meta.ID == Qualified(r.ref.Provider, r.ref.ID) && w.Catalogue.Meta.SourceFile == r.ref.File {
				s := w.Catalogue.Meta
				s.Messages = w.Catalogue.Messages
				s.Conversation = w.Catalogue.Conversation
				s.Calls = w.Catalogue.Calls
				s.Events = w.Catalogue.Events
				s.Coverage = w.Coverage
				s.CoverageLoaded = true
				s.compact = true
				r.session = &s
				r.stats.CacheBytes += int64(len(data))
				return nil
			}
		}
	}
	b := &logBuilder{r: r, s: Session{ID: Qualified(r.ref.Provider, r.ref.ID), Provider: r.ref.Provider, SourceFile: r.ref.File, Title: r.ref.ID, compact: true}, native: map[string]int{}, parents: map[string]string{}, users: map[string]string{}, seen: map[string]bool{}, results: map[string][]Source{}, resultError: map[string]bool{}}
	b.s.Coverage = Coverage{Summary: CoverageSummary{SessionID: b.s.ID, HistoricalCompleteness: "unknown; original provider records only", ReadTracking: "not_tracked"}, Items: []CoverageItem{}}
	switch r.ref.Provider {
	case "pi", "omp", "kimi", "hermes":
		n.note(b, "physical_history", "Original physical history is retained, including recorded branches, rewinds and compacted rows; this is not the client's active-branch projection.", Source{Provider: r.ref.Provider, File: r.ref.File, SessionID: b.s.ID})
	case "mcode":
		n.note(b, "display_history_only", "MiniMax runtime display messages contain conversation text, not an execution trace; missing tool calls are not inferred.", Source{Provider: r.ref.Provider, File: r.ref.File, SessionID: b.s.ID})
	}
	if r.ref.Provider == "grok" || r.ref.Provider == "gemini" || r.ref.Provider == "copilot" || r.ref.Provider == "kimi" || r.ref.Provider == "agy" && !isNativeDB(r.ref) {
		if meta, e := extendedMetadata(r.ctx, r.ref); e == nil {
			b.s.Title = meta.Title
			b.s.Directory = meta.Directory
		}
	}
	var e error
	switch {
	case n.scanStore != nil:
		e = n.scanStore(b)
	case n.closeStore != nil:
		e = n.scanCursor(b)
	case r.ref.Provider == "gemini" && strings.EqualFold(filepath.Ext(r.ref.File), ".json"):
		e = n.scanGeminiJSON(b)
	case r.ref.Provider == "cursor" && strings.EqualFold(filepath.Ext(r.ref.File), ".txt"):
		e = n.scanCursorText(b)
	default:
		e = r.scan(func(raw []byte, src Source) error {
			if raw == nil {
				b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "incomplete_tail", Source: &src, Detail: "unfinished final record excluded"})
				return nil
			}
			return n.decode(b, raw, src)
		})
	}
	if e != nil {
		return e
	}
	finishNative(b)
	r.session = &b.s
	if e = r.snapshotOK(); e != nil {
		return e
	}
	if c := r.cache; c != nil && r.stamp != "" {
		estimate := int64(len(b.s.Messages))*240 + int64(len(b.s.Calls))*1800 + int64(len(b.s.Events))*700
		if estimate <= c.MaxEntryBytes() {
			w := logWire{1, catalogueWire{1, b.s, b.s.Messages, b.s.Conversation, b.s.Calls, b.s.Events}, b.s.Coverage}
			if data, e := json.Marshal(w); e == nil {
				if current, _ := sourceStamp(r.ref.File); current == r.stamp {
					c.Put(key, stamp, data)
				}
			}
		} else {
			c.SkipLarge()
		}
	}
	return nil
}

func nativeText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		out := []string{}
		for _, v := range list {
			t := nativeText(v)
			if t != "" {
				out = append(out, t)
			}
		}
		return strings.Join(out, "\n")
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		if len(obj["stdout"]) > 0 && len(obj["stderr"]) > 0 {
			return nativeText(obj["stdout"]) + "\n" + nativeText(obj["stderr"])
		}
		for _, key := range []string{"text", "detailedContent", "content", "output", "resultForModel", "functionResponse", "response", "stdout", "message"} {
			if value, ok := obj[key]; ok {
				return nativeText(value)
			}
		}
	}
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	return string(raw)
}
func nativeTime(raw json.RawMessage) int64 {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if t, e := time.Parse(time.RFC3339Nano, s); e == nil {
			return t.UnixMilli()
		}
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		if n < 1e11 {
			n *= 1000
		}
		return int64(n)
	}
	return 0
}
func decodedInput(raw json.RawMessage) json.RawMessage {
	var s string
	if json.Unmarshal(raw, &s) == nil && json.Valid([]byte(s)) {
		return json.RawMessage(s)
	}
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}

func (n *nativeReader) message(b *logBuilder, raw json.RawMessage, src Source, id, typ string, created int64) Message {
	if id == "" {
		id = fmt.Sprintf("record_%09d", src.Seq)
	}
	if b.seen[id] {
		id += fmt.Sprintf("#%d", src.Seq)
	}
	b.seen[id] = true
	src.MessageID = id
	m := Message{ID: id, Type: typ, Seq: src.Seq, Created: created, Source: src}
	b.s.Messages = append(b.s.Messages, m)
	b.users[id] = b.user
	return m
}
func (n *nativeReader) call(b *logBuilder, m Message, native, name, inputPointer string, input json.RawMessage, src Source, status string) {
	if i, ok := b.native[native]; native != "" && ok && i >= 0 {
		return
	}
	id := fmt.Sprintf("%s@%d", m.ID, len(b.s.Calls))
	b.call(m, id, native, name, decodedInput(input), src)
	c := &b.s.Calls[len(b.s.Calls)-1]
	c.InputPointer = inputPointer
	if status != "" {
		c.Status = status
	}
}
func (n *nativeReader) result(b *logBuilder, m Message, id string, src Source, failed bool) {
	if id == "" {
		n.note(b, "orphan_tool_result", "Result has no recorded call ID; no association inferred.", src)
		return
	}
	b.results[id] = append(b.results[id], src)
	b.resultError[id] = b.resultError[id] || failed
	b.event(m, m.ID+"@result:"+id, "tool_result", "Original result recorded", src)
}

func (n *nativeReader) outcome(b *logBuilder, id string, raw json.RawMessage) {
	if n.ref.Provider == "cursor" {
		raw = decodedInput(raw)
	}
	i, ok := b.native[id]
	if !ok || i < 0 {
		return
	}
	c := &b.s.Calls[i]
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return
	}
	for _, key := range []string{"exitCode", "exit_code", "exit"} {
		var value int
		if len(obj[key]) > 0 && string(obj[key]) != "null" && json.Unmarshal(obj[key], &value) == nil {
			c.ExitCode = &value
			break
		}
	}
	for _, key := range []string{"truncated", "outputTruncated", "is_truncated"} {
		var value bool
		if len(obj[key]) > 0 && string(obj[key]) != "null" && json.Unmarshal(obj[key], &value) == nil {
			c.ResultTruncated = &value
			break
		}
	}
}

func finishNative(b *logBuilder) {
	for id, sources := range b.results {
		if i, ok := b.native[id]; ok && i >= 0 {
			c := &b.s.Calls[i]
			c.ResultSources = sources
			if b.resultError[id] {
				c.Status = "error"
			} else if c.Status == "pending" || c.Status == "running" || c.Status == "in_progress" {
				c.Status = "completed"
			}
		} else {
			for _, src := range sources {
				copy := src
				b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "orphan_tool_result", ID: id, Source: &copy, Detail: "result has no unambiguous call"})
			}
		}
	}
	counts, unanswered := map[string]int{}, map[string]int{}
	for i := range b.s.Calls {
		c := &b.s.Calls[i]
		if c.ExitCode != nil && *c.ExitCode != 0 {
			c.Status = "error"
		}
		if c.ResultTruncated != nil && *c.ResultTruncated {
			b.s.Coverage.Summary.TruncatedResults++
		}
		counts[c.UserID]++
		if c.ReplyID == "" {
			unanswered[c.UserID]++
		}
		if len(c.ResultSources) == 0 {
			b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: "missing_tool_result", ID: c.ID, Source: &c.Source, Detail: "no recorded result linked in the selected source"})
		}
	}
	for i := range b.s.Conversation {
		v := &b.s.Conversation[i]
		if v.Role == "user" {
			total, missing := counts[v.ID], unanswered[v.ID]
			v.TurnCallCount = &total
			v.UnansweredCallCount = &missing
		}
	}
	byID := map[string]Call{}
	for _, c := range b.s.Calls {
		byID[c.ID] = c
	}
	for i := range b.s.Events {
		if c, ok := byID[b.s.Events[i].ID]; ok {
			b.s.Events[i].Status = c.Status
			b.s.Events[i].ExitCode = c.ExitCode
		}
	}
	co := &b.s.Coverage.Summary
	co.Records = len(b.s.Messages)
	for _, v := range unanswered {
		co.UnansweredCalls += v
	}
	if len(b.s.Messages) > 0 {
		first, last := b.s.Messages[0].Seq, b.s.Messages[len(b.s.Messages)-1].Seq
		co.FirstSeq = &first
		co.LastSeq = &last
	}
	b.s.CoverageLoaded = true
}

func (n *nativeReader) Selected(command, mid, cid string) ([]Session, error) {
	s := *n.session
	if command == "message" {
		s.Messages = nil
		for _, m := range n.session.Messages {
			if m.ID == mid {
				raw, e := n.read(m.Source)
				if e != nil {
					return nil, e
				}
				m.Raw = raw
				s.Messages = append(s.Messages, m)
			}
		}
	} else {
		s.Calls = nil
		for _, c := range n.session.Calls {
			if c.ID == cid || c.NativeID == cid {
				if e := n.HydrateCall(&c, false); e != nil {
					return nil, e
				}
				s.Calls = append(s.Calls, c)
			}
		}
	}
	return []Session{s}, nil
}
func (n *nativeReader) HydrateEntries(entries []Entry, calls []Call, ids bool) error {
	for i := range entries {
		v := &entries[i]
		if ids {
			v.CallIDs = []string{}
			for _, c := range calls {
				if c.SessionID == v.SessionID && c.ReplyID == v.ID {
					v.CallIDs = append(v.CallIDs, c.ID)
				}
			}
		}
		if v.TextDeferred {
			sources := v.TextSources
			if len(sources) == 0 {
				sources = []Source{v.Source}
			}
			var text strings.Builder
			for _, src := range sources {
				raw, e := n.read(src)
				if e != nil {
					return e
				}
				if isAdditional(n.ref.Provider) && (v.Role == "user" || v.Role == "assistant") {
					text.WriteString(dialogueContent(decodeHermesContent(n.ref.Provider, raw)))
				} else {
					text.WriteString(nativeText(raw))
				}
			}
			v.Text = text.String()
			v.TextDeferred = false
		}
	}
	return nil
}
func (n *nativeReader) HydrateCall(c *Call, inputOnly bool) error {
	src := c.Source
	src.Pointer = ""
	record, e := n.read(src)
	if e != nil {
		return e
	}
	input, e := nativePointer(record, c.InputPointer)
	if e != nil {
		if c.InputPreview == "null" {
			input = json.RawMessage("null")
		} else {
			return e
		}
	}
	c.Input = decodedInput(input)
	if inputOnly {
		return nil
	}
	records := []json.RawMessage{}
	texts := []string{}
	for _, source := range c.ResultSources {
		whole := source
		whole.Pointer = ""
		raw, e := n.read(whole)
		if e != nil {
			return e
		}
		records = append(records, raw)
		value, e := nativePointer(raw, source.Pointer)
		if e != nil {
			return e
		}
		if source.Provider == "cursor" && strings.Contains(source.Pointer, "/toolFormerData/result") {
			value = decodedInput(value)
		}
		texts = append(texts, nativeText(decodeHermesContent(n.ref.Provider, value)))
	}
	content, _ := json.Marshal([]map[string]any{{"type": "text", "text": strings.Join(texts, "\n")}})
	meta, _ := json.Marshal(map[string]any{"status": c.Status, "exit": c.ExitCode, "result_sources": c.ResultSources})
	c.Result = &ToolResult{Text: strings.Join(texts, "\n"), Content: content, Metadata: meta}
	c.Raw, _ = json.Marshal(map[string]any{"format": "linked_original_records", "call": record, "results": records, "call_source": c.Source, "result_sources": c.ResultSources})
	return nil
}
func (n *nativeReader) ForEachCall(calls []Call, inputOnly bool, visit func(Call) error) error {
	for _, c := range calls {
		if e := n.HydrateCall(&c, inputOnly); e != nil {
			return e
		}
		if e := visit(c); e != nil {
			return e
		}
	}
	return nil
}

func (n *nativeReader) scanGeminiJSON(b *logBuilder) error {
	d := json.NewDecoder(io.NewSectionReader(n.file, 0, n.size))
	t, e := d.Token()
	if e != nil || t != json.Delim('{') {
		return fmt.Errorf("Gemini history must be a JSON object")
	}
	seq := int64(0)
	for d.More() {
		key, e := d.Token()
		if e != nil {
			return e
		}
		if key == "messages" {
			if t, e = d.Token(); e != nil || t != json.Delim('[') {
				return fmt.Errorf("Gemini messages must be an array")
			}
			for d.More() {
				var raw json.RawMessage
				if e = d.Decode(&raw); e != nil {
					return e
				}
				src := Source{Provider: "gemini", File: n.ref.File, SessionID: b.s.ID, Seq: seq, ByteOffset: d.InputOffset() - int64(len(raw)), ByteLength: int64(len(raw)), RecordPointer: fmt.Sprintf("/messages/%d", seq)}
				seq++
				n.stats.SourceBytes += int64(len(raw))
				if e = n.decode(b, raw, src); e != nil {
					return e
				}
			}
			if _, e = d.Token(); e != nil {
				return e
			}
		} else {
			var raw json.RawMessage
			if e = d.Decode(&raw); e != nil {
				return e
			}
			switch key {
			case "sessionId":
				var id string
				json.Unmarshal(raw, &id)
				if id != n.ref.ID {
					return fmt.Errorf("Gemini session ID mismatch")
				}
			case "summary":
				b.s.Title = Preview(nativeText(raw), 160)
			case "directories":
				var dirs []string
				if json.Unmarshal(raw, &dirs) == nil && len(dirs) > 0 {
					b.s.Directory = dirs[0]
				}
			}
		}
	}
	if _, e = d.Token(); e != nil {
		return e
	}
	var extra json.RawMessage
	if e = d.Decode(&extra); e != io.EOF {
		return fmt.Errorf("unexpected data after Gemini JSON object")
	}
	if b.s.Directory == "" {
		if data, e := readBounded(filepath.Join(filepath.Dir(filepath.Dir(n.ref.File)), ".project_root"), 16<<10); e == nil {
			b.s.Directory = strings.TrimSpace(string(data))
		}
	}
	return nil
}

// Use the same physical source checks for JSON documents and JSONL snapshots.
var _ Access = (*nativeReader)(nil)
