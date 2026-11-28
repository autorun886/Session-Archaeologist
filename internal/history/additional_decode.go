package history

import (
	"encoding/json"
	"fmt"
	"strings"
)

// dialogueContent keeps reasoning and tool payloads out of the first reading layer.
func dialogueContent(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var list []map[string]json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}
	out := []string{}
	for _, part := range list {
		switch rawField(part, "type") {
		case "text", "input_text", "output_text", "":
			if s := rawField(part, "text"); s != "" {
				out = append(out, s)
			}
		}
	}
	return strings.Join(out, "\n")
}
func trueField(obj map[string]json.RawMessage, key string) bool {
	var v bool
	json.Unmarshal(obj[key], &v)
	return v
}
func decodeHermesContent(p string, raw json.RawMessage) json.RawMessage {
	if p != "hermes" {
		return raw
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && strings.HasPrefix(s, "\x00json:") {
		v := json.RawMessage(strings.TrimPrefix(s, "\x00json:"))
		if json.Valid(v) {
			return v
		}
	}
	return raw
}
func firstString(obj map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		if s := rawField(obj, key); s != "" {
			return s
		}
	}
	return ""
}

func (n *nativeReader) decodeAdditional(b *logBuilder, obj map[string]json.RawMessage, raw json.RawMessage, src Source) error {
	p := n.ref.Provider
	typ := firstString(obj, "type", "role")
	id := rawField(obj, "id")
	if id == "" {
		id = rawField(obj, "uuid")
	}
	created := nativeTime(obj["timestamp"])
	if created == 0 {
		created = nativeTime(obj["time"])
	}
	if created == 0 {
		created = nativeTime(obj["ts"])
	}
	m := n.message(b, raw, src, id, typ, created)
	if cwd := rawField(obj, "cwd"); cwd != "" {
		b.s.Directory = cwd
	}
	if typ == "session" || typ == "header" {
		if sid := rawField(obj, "id"); sid != "" && sid != n.ref.ID {
			return fmt.Errorf("%s session ID mismatch", p)
		}
		return nil
	}
	if typ == "compaction" || typ == "branch_summary" {
		b.s.Coverage.Summary.Compactions++
		b.entry(m, m.ID, "compaction", nativeText(obj["summary"]), withPointer(m.Source, "/summary"))
		n.note(b, "physical_history", "Original journal order, including branch and compaction records; no active-branch reconstruction.", m.Source)
		return nil
	}
	if p == "agy" {
		return n.decodeAgy(b, m, obj)
	}
	if p == "codebuddy" || p == "workbuddy" {
		switch typ {
		case "function_call":
			n.call(b, m, rawField(obj, "callId"), rawField(obj, "name"), "/arguments", obj["arguments"], m.Source, "")
			return nil
		case "function_call_result":
			n.result(b, m, rawField(obj, "callId"), withPointer(m.Source, "/output"), statusNative(rawField(obj, "status")) == "error" || len(obj["error"]) > 0 && string(obj["error"]) != "null")
			n.outcome(b, rawField(obj, "callId"), obj["output"])
			return nil
		case "reasoning":
			b.event(m, m.ID, "reasoning", "Original reasoning record", m.Source)
			return nil
		case "ai-title":
			if s := rawField(obj, "aiTitle"); s != "" {
				b.s.Title = Preview(s, 160)
			}
			return nil
		}
	}
	prefix := ""
	message := obj
	switch p {
	case "pi", "omp", "openclaw":
		if typ != "message" {
			b.event(m, m.ID, typ, typ, m.Source)
			if typ == "branch" || typ == "leaf" || typ == "branch_summary" {
				n.note(b, "physical_history", "Branch records retained; dialogue follows physical journal order.", m.Source)
			}
			return nil
		}
		prefix = "/message"
		json.Unmarshal(obj["message"], &message)
	case "hermes":
		if len(obj["message"]) > 0 {
			prefix = "/message"
			json.Unmarshal(obj["message"], &message)
		}
	case "dsh":
		var data map[string]json.RawMessage
		json.Unmarshal(obj["data"], &data)
		switch typ {
		case "user/message":
			message = data
			prefix = "/data"
		case "assistant/message", "tool/result":
			prefix = "/data/message"
			json.Unmarshal(data["message"], &message)
		default:
			b.event(m, m.ID, typ, typ, m.Source)
			return nil
		}
		if rawField(message, "role") == "" {
			role := "assistant"
			if typ == "user/message" {
				role = "user"
			} else if typ == "tool/result" {
				role = "tool"
			}
			message["role"], _ = json.Marshal(role)
		}
		if len(obj["surfaceOp"]) > 0 && strings.Contains(string(obj["surfaceOp"]), "replace") {
			n.note(b, "model_surface_replacement", "Replacement event retained in raw history and excluded from direct user dialogue.", m.Source)
			return nil
		}
	case "kimi":
		switch typ {
		case "agent.message.appended", "human.agent.message.appended":
			prefix = "/message/message"
			var envelope map[string]json.RawMessage
			json.Unmarshal(obj["message"], &envelope)
			json.Unmarshal(envelope["message"], &message)
		case "context.append_message":
			if n.kimiHuman {
				b.event(m, m.ID, typ, typ, m.Source)
				return nil
			}
			prefix = "/message"
			json.Unmarshal(obj["message"], &message)
		default:
			if typ == "agent.switched" {
				n.note(b, "physical_history", "Agent branch switch retained; committed messages are read in original physical order.", m.Source)
			}
			b.event(m, m.ID, typ, typ, m.Source)
			return nil
		}
	case "mcode":
		if len(obj["msg_content"]) > 0 {
			message = map[string]json.RawMessage{}
			for k, v := range obj {
				message[k] = v
			}
			message["content"] = obj["msg_content"]
			prefix = ""
		}
	}
	role := rawField(message, "role")
	if role == "bashExecution" {
		id := m.ID + "@bash"
		n.call(b, m, id, "bashExecution", prefix+"/command", message["command"], m.Source, "")
		n.result(b, m, id, withPointer(m.Source, prefix+"/output"), false)
		value, _ := json.Marshal(message)
		n.outcome(b, id, value)
		if trueField(message, "cancelled") {
			if i, ok := b.native[id]; ok && i >= 0 {
				b.s.Calls[i].Status = "cancelled"
			}
		}
		return nil
	}
	if role == "tool" || role == "toolResult" {
		call := firstString(message, "tool_call_id", "toolCallId")
		n.result(b, m, call, withPointer(m.Source, prefix+"/content"), trueField(message, "isError") || trueField(message, "is_error"))
		n.outcome(b, call, message["content"])
		value, _ := json.Marshal(message)
		n.outcome(b, call, value)
		return nil
	}
	if role != "user" && role != "assistant" {
		b.event(m, m.ID, typ, typ, m.Source)
		return nil
	}
	content := message["content"]
	pointer := prefix + "/content"
	if p == "mcode" && len(obj["msg_content"]) > 0 {
		pointer = "/msg_content"
	}
	if text := dialogueContent(content); text != "" {
		b.entry(m, m.ID, role, text, withPointer(m.Source, pointer))
	}
	var blocks []map[string]json.RawMessage
	json.Unmarshal(content, &blocks)
	for i, block := range blocks {
		base := fmt.Sprintf("%s/content/%d", prefix, i)
		switch rawField(block, "type") {
		case "toolCall", "tool-call", "tool_use":
			key := "arguments"
			if len(block["input"]) > 0 {
				key = "input"
			}
			n.call(b, m, rawField(block, "id"), rawField(block, "name"), base+"/"+key, block[key], withPointer(m.Source, base), "")
		case "tool_result":
			n.result(b, m, rawField(block, "tool_use_id"), withPointer(m.Source, base+"/content"), trueField(block, "is_error"))
		case "thinking", "think", "reasoning":
			b.event(m, m.ID+fmt.Sprintf("@%d", i), "reasoning", "Original reasoning block", withPointer(m.Source, base))
		}
	}
	for _, field := range []string{"tool_calls", "toolCalls"} {
		var calls []map[string]json.RawMessage
		json.Unmarshal(decodedInput(message[field]), &calls)
		for i, call := range calls {
			base := fmt.Sprintf("%s/%s/%d", prefix, field, i)
			f := call
			ptr := base
			if len(call["function"]) > 0 {
				json.Unmarshal(call["function"], &f)
				ptr += "/function"
			}
			status := ""
			if p == "hermes" {
				status = "unknown"
			}
			n.call(b, m, rawField(call, "id"), rawField(f, "name"), ptr+"/arguments", f["arguments"], withPointer(m.Source, base), status)
		}
	}
	return nil
}

func (n *nativeReader) decodeAgy(b *logBuilder, m Message, obj map[string]json.RawMessage) error {
	typ := rawField(obj, "type")
	switch {
	case typ == "USER_INPUT":
		b.entry(m, m.ID, "user", nativeText(obj["content"]), withPointer(m.Source, "/content"))
		n.agyPending = nil
	case typ == "PLANNER_RESPONSE" || rawField(obj, "source") == "MODEL" && !n.agyToolResult(b, obj):
		n.agyPending = nil
		if text := dialogueContent(obj["content"]); text != "" {
			b.entry(m, m.ID, "assistant", text, withPointer(m.Source, "/content"))
		}
		var calls []map[string]json.RawMessage
		json.Unmarshal(obj["tool_calls"], &calls)
		for i, c := range calls {
			base := fmt.Sprintf("/tool_calls/%d", i)
			f := c
			ptr := base
			if len(c["function"]) > 0 {
				json.Unmarshal(c["function"], &f)
				ptr += "/function"
			}
			id := rawField(c, "id")
			if id == "" {
				id = fmt.Sprintf("step-%d-call-%d", m.Seq, i)
			}
			n.call(b, m, id, rawField(f, "name"), ptr+"/arguments", f["arguments"], withPointer(m.Source, base), "")
			n.agyPending = append(n.agyPending, id)
		}
	case n.agyToolResult(b, obj):
		id := n.agyPending[0]
		n.agyPending = n.agyPending[1:]
		key := "content"
		if len(obj[key]) == 0 {
			key = "error"
		}
		n.result(b, m, id, withPointer(m.Source, "/"+key), rawField(obj, "status") == "ERROR" || rawField(obj, "error") != "")
		n.outcome(b, id, obj[key])
		if i, ok := b.native[id]; ok && i >= 0 {
			status := "unknown"
			switch rawField(obj, "status") {
			case "DONE":
				status = "completed"
			case "ERROR", "INVALID":
				status = "error"
			case "CANCELLED", "CANCELED", "INTERRUPTED":
				status = "cancelled"
			}
			b.s.Calls[i].Status = status
			raw, _ := json.Marshal(obj)
			n.outcome(b, id, raw)
		}
		n.note(b, "ordered_tool_result", "Antigravity records omit result call IDs; paired with the next pending call in provider order.", m.Source)
	default:
		b.event(m, m.ID, typ, typ, m.Source)
	}
	return nil
}

func (n *nativeReader) agyToolResult(b *logBuilder, obj map[string]json.RawMessage) bool {
	if len(n.agyPending) == 0 {
		return false
	}
	typ := rawField(obj, "type")
	if typ == "GENERIC" {
		return true
	}
	if typ == "ERROR_MESSAGE" && (rawField(obj, "source") == "" || rawField(obj, "source") == "SYSTEM") {
		return true
	}
	if rawField(obj, "source") != "MODEL" || typ == "PLANNER_RESPONSE" {
		return false
	}
	i, ok := b.native[n.agyPending[0]]
	if !ok || i < 0 {
		return false
	}
	name := b.s.Calls[i].Tool
	switch name {
	case "replace_file_content", "edit_file", "multi_replace_file_content", "write_to_file", "write_file":
		return typ == "CODE_ACTION"
	case "list_dir":
		return typ == "LIST_DIRECTORY"
	case "run_command", "run_shell_command":
		return typ == "RUN_COMMAND" || typ == "RUN_SHELL_COMMAND"
	}
	return strings.EqualFold(name, typ)
}
