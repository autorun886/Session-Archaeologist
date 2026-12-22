package history

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

type Event struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	MessageID string `json:"message_id"`
	Type      string `json:"type"`
	UserID    string `json:"user_id,omitempty"`
	ReplyID   string `json:"reply_id,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Status    string `json:"status,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Created   int64  `json:"created"`
	Preview   string `json:"preview,omitempty"`
	Source    Source `json:"source"`
}

func Preview(text string, n int) string {
	if n < 0 {
		n = 0
	}
	count := 0
	for i := range text {
		if count == n {
			return text[:i] + "…"
		}
		count++
	}
	return text
}

func textCharacters(text string) int { return utf8.RuneCountInString(text) }

func InputPreview(raw json.RawMessage, n int) string {
	var input map[string]json.RawMessage
	text := string(raw)
	if json.Unmarshal(raw, &input) == nil {
		for _, k := range []string{"command", "path", "filePath", "file_path", "target_file", "absolute_path", "targetFile", "pattern", "query", "description"} {
			var s string
			if json.Unmarshal(input[k], &s) == nil && s != "" {
				text = k + ": " + s
				break
			}
		}
	}
	return Preview(text, n)
}

func messageEvent(m Message, user, text string) Event {
	return Event{ID: m.ID, SessionID: m.Source.SessionID, MessageID: m.ID, Type: m.Type, UserID: user, Created: m.Created, Preview: Preview(text, 200), Source: m.Source}
}

type Window struct {
	SessionID   string   `json:"session_id"`
	AnchorIDs   []string `json:"anchor_ids"`
	Start       int      `json:"window_start"`
	End         int      `json:"window_end_exclusive"`
	TotalEvents int      `json:"total_events"`
	Events      []Event  `json:"-"`
}

// Context treats a message ID as a block of all its parts; exact event IDs and
// native call IDs anchor one event. Before/after are measured in recorded events.
func Context(sessions []Session, at string, before, after int) (Window, error) {
	if before < 0 || after < 0 {
		return Window{}, fmt.Errorf("before/after must be non-negative")
	}
	var result Window
	matches := 0
	for _, s := range sessions {
		first, last := -1, -1
		native := ""
		for _, c := range s.Calls {
			if c.NativeID == at {
				if native != "" {
					return Window{}, fmt.Errorf("ambiguous native call ID %s", at)
				}
				native = c.ID
			}
		}
		for i, e := range s.Events {
			if e.ID == at || e.MessageID == at || (native != "" && e.ID == native) {
				if first < 0 {
					first = i
				}
				last = i
			}
		}
		if first < 0 {
			continue
		}
		matches++
		start, end := first-min(first, before), last+1+min(after, len(s.Events)-last-1)
		ids := []string{}
		for _, e := range s.Events[first : last+1] {
			ids = append(ids, e.ID)
		}
		result = Window{SessionID: s.ID, AnchorIDs: ids, Start: start, End: end, TotalEvents: len(s.Events), Events: s.Events[start:end]}
	}
	if matches != 1 {
		return Window{}, fmt.Errorf("anchor %s resolves in %d sessions; select one session and an exact ID", at, matches)
	}
	return result, nil
}

func (c Call) Failed() bool {
	return c.NestedToolErrors > 0 || c.Status == "error" || (c.ExitCode != nil && *c.ExitCode != 0)
}

type FileOperation struct {
	Path      string `json:"path"`
	Operation string `json:"operation"`
	CallID    string `json:"call_id"`
	Source    Source `json:"source"`
}
type Attention struct {
	CallID    string `json:"call_id"`
	ToolError bool   `json:"tool_error"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Truncated bool   `json:"truncated"`
}
type Overview struct {
	SessionID           string          `json:"session_id"`
	UserID              string          `json:"user_id,omitempty"`
	ReplyID             string          `json:"reply_id,omitempty"`
	Request             string          `json:"request_preview"`
	StartSeq            int64           `json:"start_seq"`
	EndSeq              int64           `json:"end_seq"`
	Calls               int             `json:"calls"`
	Tools               map[string]int  `json:"tools"`
	ToolErrors          int             `json:"tool_errors"`
	NestedToolErrors    int             `json:"nested_tool_errors,omitempty"`
	NonzeroExits        int             `json:"nonzero_exits"`
	TruncatedResults    int             `json:"truncated_results"`
	Unanswered          int             `json:"unanswered_calls"`
	Compactions         int             `json:"compactions"`
	Attention           []Attention     `json:"attention_examples"`
	AttentionTotal      int             `json:"attention_total"`
	Files               []FileOperation `json:"file_operations"`
	FileOperationsTotal int             `json:"file_operations_total"`
	FileOperationsScope string          `json:"file_operations_scope"`
}

func Overviews(sessions []Session, scope Scope) []Overview {
	out := []Overview{}
	for _, s := range sessions {
		if scope.SessionID != "" && s.ID != scope.SessionID {
			continue
		}
		users := []string{}
		requests := map[string]string{}
		for _, e := range s.Conversation {
			if e.Role == "user" {
				users = append(users, e.ID)
				requests[e.ID] = e.Text
			}
		}
		// Preserve executions recorded before the first user message as their own group.
		for _, c := range s.Calls {
			if c.UserID == "" {
				users = append([]string{""}, users...)
				break
			}
		}
		if len(users) == 0 {
			for _, e := range s.Conversation {
				if e.Role == "assistant" {
					users = append(users, "")
					break
				}
			}
		}
		for _, user := range users {
			if scope.UserID != "" && user != scope.UserID {
				continue
			}
			v := Overview{SessionID: s.ID, UserID: user, ReplyID: scope.ReplyID, Request: Preview(requests[user], 240), Tools: map[string]int{}, Attention: []Attention{}, Files: []FileOperation{}, FileOperationsScope: "structured tool inputs only; shell file changes are not inferred"}
			startSet := false
			for _, e := range s.Events {
				if e.UserID == user {
					if !startSet || e.Source.Seq < v.StartSeq {
						v.StartSeq = e.Source.Seq
						startSet = true
					}
					v.EndSeq = e.Source.Seq
					if e.Type == "compaction" {
						v.Compactions++
					}
				}
			}
			for _, c := range s.Calls {
				if c.UserID != user || !scope.Contains(c) {
					continue
				}
				v.NestedToolErrors += c.NestedToolErrors
				v.Calls++
				v.Tools[c.Tool]++
				if c.Status == "error" {
					v.ToolErrors++
				}
				if c.ExitCode != nil && *c.ExitCode != 0 {
					v.NonzeroExits++
				}
				truncated := c.ResultTruncated != nil && *c.ResultTruncated
				if truncated {
					v.TruncatedResults++
				}
				if c.ReplyID == "" {
					v.Unanswered++
				}
				if c.Failed() || truncated {
					v.AttentionTotal++
					if len(v.Attention) < 5 {
						v.Attention = append(v.Attention, Attention{c.ID, c.Status == "error", c.ExitCode, truncated})
					}
				}
				for _, f := range fileOperations(c) {
					v.FileOperationsTotal++
					if len(v.Files) < 5 {
						v.Files = append(v.Files, f)
					}
				}
			}
			if scope.ReplyID != "" {
				found := false
				for _, e := range s.Conversation {
					if e.ID == scope.ReplyID && e.UserID == user {
						found = true
						v.StartSeq = e.Source.Seq
						v.EndSeq = e.Source.Seq
					}
				}
				if !found {
					continue
				}
				for _, c := range s.Calls {
					if scope.Contains(c) && c.Source.Seq < v.StartSeq {
						v.StartSeq = c.Source.Seq
					}
				}
				v.Compactions = 0
				for _, e := range s.Events {
					if e.Type == "compaction" && e.Source.Seq >= v.StartSeq && e.Source.Seq <= v.EndSeq {
						v.Compactions++
					}
				}
			}
			out = append(out, v)
		}
	}
	return out
}

// FileOperations exposes the complete structured inventory behind overview samples.
func FileOperations(sessions []Session, scope Scope) []FileOperation {
	out := []FileOperation{}
	for _, s := range sessions {
		for _, c := range s.Calls {
			if scope.Contains(c) {
				out = append(out, fileOperations(c)...)
			}
		}
	}
	return out
}

func fileOperations(c Call) []FileOperation {
	if len(c.Input) == 0 {
		return c.StoredFiles
	}
	name := strings.ToLower(c.Tool)
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	fileTool := name == "write" || name == "edit" || name == "read" || name == "write_file" || name == "edit_file" || name == "read_file" || name == "replace" || name == "search_replace" || name == "create_file" || name == "view" || name == "create"
	if !fileTool && name != "apply_patch" {
		return nil
	}
	var input map[string]json.RawMessage
	if json.Unmarshal(c.Input, &input) != nil {
		if name != "apply_patch" {
			return nil
		}
		var patch string
		if json.Unmarshal(c.Input, &patch) != nil {
			return nil
		}
		input = map[string]json.RawMessage{"patch": c.Input}
	}
	out := []FileOperation{}
	if fileTool {
		for _, k := range []string{"path", "filePath", "file_path", "target_file", "absolute_path", "targetFile", "relative_path"} {
			var p string
			if json.Unmarshal(input[k], &p) == nil && p != "" {
				return []FileOperation{{p, name, c.ID, c.Source}}
			}
		}
	}
	if name == "apply_patch" {
		keys := []string{}
		for k := range input {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			var patch string
			if json.Unmarshal(input[k], &patch) != nil {
				continue
			}
			for _, line := range strings.Split(patch, "\n") {
				for _, op := range []string{"Add", "Update", "Delete"} {
					prefix := "*** " + op + " File: "
					if strings.HasPrefix(line, prefix) {
						out = append(out, FileOperation{strings.TrimSpace(strings.TrimPrefix(line, prefix)), strings.ToLower(op), c.ID, c.Source})
					}
				}
			}
		}
	}
	return out
}
