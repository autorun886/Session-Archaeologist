package history

import (
	"encoding/json"
	"fmt"
	"strings"
)

func rawField(obj map[string]json.RawMessage, key string) string {
	var s string
	json.Unmarshal(obj[key], &s)
	return s
}
func statusNative(s string) string {
	switch strings.ToLower(s) {
	case "success", "completed", "complete", "done":
		return "completed"
	case "failed", "error":
		return "error"
	case "in_progress", "running":
		return "running"
	case "cancelled", "canceled":
		return "cancelled"
	}
	return "pending"
}
func withPointer(s Source, p string) Source { s.Pointer = p; return s }
func (n *nativeReader) note(b *logBuilder, kind, detail string, src Source) {
	b.s.Coverage.Items = append(b.s.Coverage.Items, CoverageItem{SessionID: b.s.ID, Kind: kind, Source: &src, Detail: detail})
}

func (n *nativeReader) decode(b *logBuilder, raw json.RawMessage, src Source) error {
	if e := n.ctx.Err(); e != nil {
		return e
	}
	var obj map[string]json.RawMessage
	if e := json.Unmarshal(raw, &obj); e != nil {
		return e
	}
	switch n.ref.Provider {
	case "pi", "omp", "openclaw", "hermes", "dsh", "kimi", "codebuddy", "workbuddy", "mcode", "zcode", "agy":
		return n.decodeAdditional(b, obj, raw, src)
	case "copilot":
		return n.decodeCopilot(b, obj, raw, src)
	case "gemini":
		return n.decodeGemini(b, obj, raw, src)
	case "grok":
		return n.decodeGrok(b, obj, raw, src)
	case "cursor":
		return n.decodeCursor(b, obj, raw, src)
	}
	return fmt.Errorf("unsupported native provider %s", n.ref.Provider)
}

func (n *nativeReader) decodeCopilot(b *logBuilder, obj map[string]json.RawMessage, raw json.RawMessage, src Source) error {
	typ := rawField(obj, "type")
	var data map[string]json.RawMessage
	json.Unmarshal(obj["data"], &data)
	id := rawField(obj, "id")
	if id == "" {
		id = rawField(data, "messageId")
	}
	m := n.message(b, raw, src, id, typ, nativeTime(obj["timestamp"]))
	if agent := rawField(obj, "agentId"); agent != "" || rawField(data, "parentToolCallId") != "" {
		n.note(b, "subagent_event", "Sub-agent event retained as original message; excluded from parent dialogue and call attribution.", m.Source)
		b.event(m, m.ID, "subagent", typ, m.Source)
		return nil
	}
	switch typ {
	case "session.start":
		if sid := rawField(data, "sessionId"); sid != "" && sid != n.ref.ID {
			return fmt.Errorf("Copilot session ID mismatch")
		}
		var c struct{ Cwd string }
		json.Unmarshal(data["context"], &c)
		if c.Cwd != "" {
			b.s.Directory = c.Cwd
		}
	case "session.context_changed":
		if cwd := rawField(data, "cwd"); cwd != "" {
			b.s.Directory = cwd
		}
	case "user.message", "assistant.message":
		role := "assistant"
		if typ == "user.message" {
			role = "user"
		}
		text := nativeText(data["content"])
		if text != "" {
			b.entry(m, m.ID, role, text, withPointer(m.Source, "/data/content"))
		}
		var calls []map[string]json.RawMessage
		json.Unmarshal(data["toolRequests"], &calls)
		for i, c := range calls {
			p := fmt.Sprintf("/data/toolRequests/%d", i)
			n.call(b, m, rawField(c, "toolCallId"), rawField(c, "name"), p+"/arguments", c["arguments"], withPointer(m.Source, p), "")
		}
	case "tool.execution_start":
		n.call(b, m, rawField(data, "toolCallId"), rawField(data, "toolName"), "/data/arguments", data["arguments"], withPointer(m.Source, "/data"), "running")
	case "tool.execution_complete":
		var success *bool
		json.Unmarshal(data["success"], &success)
		for _, field := range []string{"result", "error"} {
			if value := data[field]; len(value) > 0 && string(value) != "null" {
				n.result(b, m, rawField(data, "toolCallId"), withPointer(m.Source, "/data/"+field), success != nil && !*success)
				n.outcome(b, rawField(data, "toolCallId"), value)
			}
		}
	case "session.compaction_complete":
		b.s.Coverage.Summary.Compactions++
		b.entry(m, m.ID, "compaction", nativeText(data["summaryContent"]), withPointer(m.Source, "/data/summaryContent"))
	default:
		b.event(m, m.ID, typ, typ, m.Source)
	}
	return nil
}

func (n *nativeReader) decodeGemini(b *logBuilder, obj map[string]json.RawMessage, raw json.RawMessage, src Source) error {
	prefix := src.Pointer
	if sid := rawField(obj, "sessionId"); sid != "" {
		if sid != n.ref.ID {
			return fmt.Errorf("Gemini session ID mismatch")
		}
		if s := rawField(obj, "summary"); s != "" {
			b.s.Title = Preview(s, 160)
		}
		var dirs []string
		json.Unmarshal(obj["directories"], &dirs)
		if len(dirs) > 0 {
			b.s.Directory = dirs[0]
		}
		if list := obj["messages"]; len(list) > 0 {
			var messages []json.RawMessage
			if e := json.Unmarshal(list, &messages); e != nil {
				return e
			}
			for i, m := range messages {
				source := src
				source.Pointer = fmt.Sprintf("%s/messages/%d", prefix, i)
				if e := n.decode(b, m, source); e != nil {
					return e
				}
			}
		}
		return nil
	}
	if set := obj["$set"]; len(set) > 0 {
		n.note(b, "journal_set", "Gemini metadata/checkpoint update retained. Conversation shows physical history, including earlier revisions.", src)
		var data map[string]json.RawMessage
		json.Unmarshal(set, &data)
		if summary := rawField(data, "summary"); summary != "" {
			b.s.Title = Preview(summary, 160)
		}
		var messages []json.RawMessage
		json.Unmarshal(data["messages"], &messages)
		for i, m := range messages {
			if e := n.decode(b, m, withPointer(src, fmt.Sprintf("%s/$set/messages/%d", prefix, i))); e != nil {
				return e
			}
		}
		return nil
	}
	if rewind := obj["$rewindTo"]; len(rewind) > 0 {
		m := n.message(b, raw, src, "", "rewind", 0)
		b.event(m, m.ID, "rewind", "Gemini rewind directive", m.Source)
		n.note(b, "rewind", "Original journal view retains records preceding a rewind; not an active-branch reconstruction.", m.Source)
		return nil
	}
	if patch := obj["$patch"]; len(patch) > 0 {
		m := n.message(b, raw, src, "", "patch", 0)
		n.note(b, "journal_patch", "Original Gemini patch record; results linked by tool ID without replacing raw records.", m.Source)
		var p map[string]json.RawMessage
		json.Unmarshal(patch, &p)
		var updates []json.RawMessage
		json.Unmarshal(p["updates"], &updates)
		if len(updates) == 0 {
			updates = []json.RawMessage{patch}
		}
		for j, update := range updates {
			var u map[string]json.RawMessage
			json.Unmarshal(update, &u)
			base := prefix + "/$patch"
			if len(p["updates"]) > 0 {
				base += fmt.Sprintf("/updates/%d", j)
			}
			var calls []map[string]json.RawMessage
			json.Unmarshal(u["toolCalls"], &calls)
			for i, c := range calls {
				if len(c["result"]) > 0 && string(c["result"]) != "null" {
					n.result(b, m, rawField(c, "id"), withPointer(m.Source, fmt.Sprintf("%s/toolCalls/%d/result", base, i)), false)
				}
			}
			if text := nativeText(u["content"]); text != "" {
				b.entry(m, m.ID+fmt.Sprintf("@update%d", j), "assistant", text, withPointer(m.Source, base+"/content"))
			}
		}
		return nil
	}
	typ := rawField(obj, "type")
	id := rawField(obj, "id")
	m := n.message(b, raw, src, id, typ, nativeTime(obj["timestamp"]))
	if typ == "user" || typ == "gemini" {
		role := "assistant"
		if typ == "user" {
			role = "user"
		}
		if text := nativeText(obj["content"]); text != "" {
			b.entry(m, m.ID, role, text, withPointer(m.Source, prefix+"/content"))
		}
	}
	var calls []map[string]json.RawMessage
	json.Unmarshal(obj["toolCalls"], &calls)
	for i, c := range calls {
		p := fmt.Sprintf("%s/toolCalls/%d", prefix, i)
		n.call(b, m, rawField(c, "id"), rawField(c, "name"), p+"/args", c["args"], withPointer(m.Source, p), statusNative(rawField(c, "status")))
		field := "result"
		if display := c["resultDisplay"]; len(display) > 0 && string(display) != "null" && string(display) != "\"\"" {
			field = "resultDisplay"
		}
		if result := c[field]; len(result) > 0 && string(result) != "null" {
			n.result(b, m, rawField(c, "id"), withPointer(m.Source, p+"/"+field), statusNative(rawField(c, "status")) == "error")
			n.outcome(b, rawField(c, "id"), result)
		}
	}
	if len(calls) == 0 && typ != "user" && typ != "gemini" {
		b.event(m, m.ID, typ, nativeText(obj["content"]), m.Source)
	}
	return nil
}

func (n *nativeReader) decodeGrok(b *logBuilder, obj map[string]json.RawMessage, raw json.RawMessage, src Source) error {
	if filepathBase(n.ref.File) == "chat_history.jsonl" {
		return n.decodeGrokChat(b, obj, raw, src)
	}
	var params map[string]json.RawMessage
	prefix := "/params/update"
	if json.Unmarshal(obj["params"], &params) != nil {
		params = obj
		prefix = "/update"
	}
	if sid := rawField(params, "sessionId"); sid != "" && sid != n.ref.ID {
		return fmt.Errorf("Grok session ID mismatch")
	}
	var update map[string]json.RawMessage
	json.Unmarshal(params["update"], &update)
	typ := rawField(update, "sessionUpdate")
	if typ == "" {
		typ = rawField(update, "type")
	}
	m := n.message(b, raw, src, "", typ, nativeTime(obj["timestamp"]))
	switch typ {
	case "user_message_chunk", "agent_message_chunk":
		role := "assistant"
		if typ == "user_message_chunk" {
			role = "user"
		}
		n.chunkEntry(b, m, role, nativeText(update["content"]), withPointer(m.Source, prefix+"/content"))
	case "agent_thought_chunk":
		b.event(m, m.ID, "reasoning", "Internal thought record", m.Source)
	case "tool_call":
		name := rawField(update, "title")
		n.call(b, m, rawField(update, "toolCallId"), name, prefix+"/rawInput", update["rawInput"], withPointer(m.Source, prefix), statusNative(rawField(update, "status")))
		n.grokResult(b, m, update, prefix)
	case "tool_call_update":
		id := rawField(update, "toolCallId")
		if i, ok := b.native[id]; ok && i >= 0 {
			c := &b.s.Calls[i]
			if len(update["rawInput"]) > 0 && (c.InputPreview == "null" || c.InputPreview == "") {
				c.InputPointer = prefix + "/rawInput"
				c.Source = m.Source
				c.InputPreview = InputPreview(decodedInput(update["rawInput"]), 240)
			}
			if s := rawField(update, "status"); s != "" {
				c.Status = statusNative(s)
			}
		}
		n.grokResult(b, m, update, prefix)
	default:
		b.event(m, m.ID, typ, typ, m.Source)
		if strings.Contains(typ, "compaction") {
			b.s.Coverage.Summary.Compactions++
			n.note(b, "compaction", "Grok compaction directive retained in original update log.", m.Source)
		}
		if strings.Contains(typ, "rewind") {
			n.note(b, "rewind", "Physical update history includes rewind directives; no active-branch reconstruction is inferred.", m.Source)
		}
	}
	return nil
}
func (n *nativeReader) grokResult(b *logBuilder, m Message, u map[string]json.RawMessage, prefix string) {
	status := statusNative(rawField(u, "status"))
	if status != "completed" && status != "error" {
		return
	}
	field := "rawOutput"
	if len(u[field]) == 0 {
		field = "content"
	}
	if len(u[field]) > 0 {
		n.result(b, m, rawField(u, "toolCallId"), withPointer(m.Source, prefix+"/"+field), status == "error")
		n.outcome(b, rawField(u, "toolCallId"), u[field])
	}
}
func (n *nativeReader) chunkEntry(b *logBuilder, m Message, role, text string, src Source) {
	if text == "" {
		return
	}
	if len(b.s.Conversation) > 0 {
		last := &b.s.Conversation[len(b.s.Conversation)-1]
		end := last.Source.Seq
		if len(last.TextSources) > 0 {
			end = last.TextSources[len(last.TextSources)-1].Seq
		}
		if last.Role == role && end+1 == m.Seq {
			if len(last.TextSources) == 0 {
				last.TextSources = []Source{last.Source}
			}
			last.TextSources = append(last.TextSources, src)
			last.Text = Preview(last.Text+text, 240)
			last.TextCharacters += textCharacters(text)
			last.TextDeferred = last.TextCharacters > 240
			b.event(m, m.ID, role, text, src)
			return
		}
	}
	b.entry(m, m.ID, role, text, src)
}
func filepathBase(s string) string {
	parts := strings.Split(strings.ReplaceAll(s, "\\", "/"), "/")
	return parts[len(parts)-1]
}
func (n *nativeReader) decodeGrokChat(b *logBuilder, o map[string]json.RawMessage, raw json.RawMessage, src Source) error {
	typ := rawField(o, "type")
	if typ == "" {
		typ = rawField(o, "role")
	}
	m := n.message(b, raw, src, rawField(o, "id"), typ, nativeTime(o["timestamp"]))
	if len(b.s.Messages) == 1 {
		n.note(b, "fallback_chat_history", "updates.jsonl is absent or explicitly bypassed. Reading raw model-facing chat history; compaction may have removed earlier messages.", m.Source)
	}
	if typ == "user" || typ == "assistant" {
		if text := nativeText(o["content"]); text != "" {
			b.entry(m, m.ID, typ, text, withPointer(m.Source, "/content"))
		}
	}
	var calls []struct {
		ID       string
		Function struct {
			Name      string
			Arguments json.RawMessage
		}
	}
	json.Unmarshal(o["tool_calls"], &calls)
	for i, c := range calls {
		p := fmt.Sprintf("/tool_calls/%d", i)
		n.call(b, m, c.ID, c.Function.Name, p+"/function/arguments", c.Function.Arguments, withPointer(m.Source, p), "")
	}
	if typ == "tool" {
		id := rawField(o, "tool_call_id")
		if id == "" {
			id = rawField(o, "call_id")
		}
		n.result(b, m, id, withPointer(m.Source, "/content"), false)
	}
	return nil
}

func (n *nativeReader) decodeCursor(b *logBuilder, o map[string]json.RawMessage, raw json.RawMessage, src Source) error {
	prefix := src.Pointer
	var typ int
	json.Unmarshal(o["type"], &typ)
	role := "assistant"
	if typ == 1 || rawField(o, "role") == "user" || rawField(o, "type") == "user" {
		role = "user"
	}
	m := n.message(b, raw, src, rawField(o, "bubbleId"), role, nativeTime(o["createdAt"]))
	if dir := rawField(o, "workspaceProjectDir"); dir != "" {
		b.s.Directory = dir
	}
	var tool map[string]json.RawMessage
	json.Unmarshal(o["toolFormerData"], &tool)
	if rawField(tool, "name") != "" || rawField(tool, "toolCallId") != "" {
		field := "rawArgs"
		if len(tool[field]) == 0 {
			field = "params"
		}
		id := rawField(tool, "toolCallId")
		n.call(b, m, id, rawField(tool, "name"), prefix+"/toolFormerData/"+field, tool[field], withPointer(m.Source, prefix+"/toolFormerData"), statusNative(rawField(tool, "status")))
		output := "result"
		if len(tool[output]) == 0 {
			output = "error"
		}
		if len(tool[output]) > 0 && string(tool[output]) != "\"\"" {
			n.result(b, m, id, withPointer(m.Source, prefix+"/toolFormerData/"+output), statusNative(rawField(tool, "status")) == "error")
			n.outcome(b, id, tool[output])
		}
		return nil
	}
	if text := nativeText(o["text"]); text != "" {
		b.entry(m, m.ID, role, text, withPointer(m.Source, prefix+"/text"))
	} else if len(o["message"]) > 0 {
		var message map[string]json.RawMessage
		json.Unmarshal(o["message"], &message)
		if text := nativeText(message["content"]); text != "" {
			b.entry(m, m.ID, role, text, withPointer(m.Source, prefix+"/message/content"))
		}
	}
	return nil
}
