package history

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

var opaqueIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,199}$`)

func normalizeProvider(p string) string {
	switch p {
	case "grokbuild", "grok-build":
		return "grok"
	case "antigravity":
		return "agy"
	case "minimax", "minimax-code":
		return "mcode"
	case "oh-my-pi":
		return "omp"
	}
	return p
}
func isExtendedProvider(p string) bool {
	for _, v := range ExtendedProviders() {
		if p == v {
			return true
		}
	}
	return false
}
func DefaultCursorRoot() string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		root := os.Getenv("APPDATA")
		if root == "" {
			root = filepath.Join(home, "AppData", "Roaming")
		}
		return filepath.Join(root, "Cursor", "User")
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Cursor", "User")
	default:
		root := os.Getenv("XDG_CONFIG_HOME")
		if root == "" {
			root = filepath.Join(home, ".config")
		}
		return filepath.Join(root, "Cursor", "User")
	}
}
func providerRoot(p string, r Roots) string {
	if v, ok := r.Additional[p]; ok {
		return v
	}
	switch p {
	case "cursor":
		return r.Cursor
	case "copilot":
		return r.Copilot
	case "gemini":
		return r.Gemini
	case "grok":
		return r.Grok
	}
	return ""
}

func walkProvider(ctx context.Context, p string, roots Roots, visit func(SessionRef) error, warn func(string, error)) error {
	if isAdditional(p) {
		return walkAdditional(ctx, p, roots, visit, warn)
	}
	base := providerRoot(p, roots)
	if base == "" {
		return nil
	}
	if p == "cursor" {
		return walkCursor(ctx, base, visit, warn)
	}
	dirs := []string{base}
	switch p {
	case "copilot":
		dirs = []string{filepath.Join(base, "session-state")}
	case "gemini":
		dirs = []string{filepath.Join(base, "tmp")}
	case "grok":
		dirs = []string{filepath.Join(base, "sessions"), filepath.Join(base, "archived_sessions")}
	}
	for _, dir := range dirs {
		if _, e := os.Stat(dir); os.IsNotExist(e) {
			continue
		}
		e := filepath.WalkDir(dir, func(path string, d fs.DirEntry, e error) error {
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
			name := d.Name()
			match := p == "copilot" && name == "events.jsonl" || p == "grok" && name == "summary.json" || p == "gemini" && strings.HasPrefix(name, "session-") && (strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl"))
			if !match {
				return nil
			}
			if p == "gemini" && strings.HasSuffix(name, ".json") {
				if _, e := os.Stat(strings.TrimSuffix(path, ".json") + ".jsonl"); e == nil {
					return nil
				}
			}
			r, ok, e := detectExtended(path)
			if e != nil {
				warn(path, e)
				return nil
			}
			if !ok {
				return nil
			}
			return visit(r)
		})
		if e != nil {
			return e
		}
	}
	return nil
}

func resolveExtended(provider, id string, roots Roots) (SessionRef, error) {
	key := Qualified(provider, id)
	if path := roots.Files[key]; path != "" {
		abs, e := filepath.Abs(path)
		if e != nil {
			return SessionRef{}, e
		}
		if _, e = os.Stat(abs); e != nil {
			return SessionRef{}, e
		}
		return SessionRef{provider, id, abs}, nil
	}
	found := []SessionRef{}
	var scanErr error
	e := walkProvider(context.Background(), provider, roots, func(r SessionRef) error {
		if r.ID == id {
			found = append(found, r)
		}
		return nil
	}, func(_ string, e error) {
		if scanErr == nil {
			scanErr = e
		}
	})
	if e != nil {
		return SessionRef{}, e
	}
	if len(found) != 1 {
		if len(found) == 0 && scanErr != nil {
			return SessionRef{}, fmt.Errorf("session %s not resolved: %w", key, scanErr)
		}
		return SessionRef{}, fmt.Errorf("session %s resolves to %d sources; use --source-map %s=PATH", key, len(found), key)
	}
	return found[0], nil
}

func detectExtended(path string) (SessionRef, bool, error) {
	if r, ok, e := detectAdditional(path); ok || e != nil {
		return r, ok, e
	}
	abs, e := filepath.Abs(path)
	if e != nil {
		return SessionRef{}, false, e
	}
	name := strings.ToLower(filepath.Base(abs))
	if name == "state.vscdb" || name == "state.vscdb.backup" {
		return SessionRef{}, true, fmt.Errorf("Cursor SQLite holds multiple sessions; use -s cursor:ID --source-map cursor:ID=%s or discover --cursor-home", abs)
	}
	if name == "summary.json" {
		data, e := readBounded(abs, 1<<20)
		if e != nil {
			return SessionRef{}, true, e
		}
		var v struct{ Info struct{ ID string } }
		if e = json.Unmarshal(data, &v); e == nil && v.Info.ID != "" {
			for _, log := range []string{"updates.jsonl", "chat_history.jsonl"} {
				p := filepath.Join(filepath.Dir(abs), log)
				if _, e := os.Stat(p); e == nil {
					return SessionRef{"grok", v.Info.ID, p}, true, nil
				}
			}
			return SessionRef{}, true, fmt.Errorf("Grok summary has no conversation log")
		}
	}
	if name == "updates.jsonl" || name == "chat_history.jsonl" {
		summary := filepath.Join(filepath.Dir(abs), "summary.json")
		if data, e := readBounded(summary, 1<<20); e == nil {
			var v struct{ Info struct{ ID string } }
			if json.Unmarshal(data, &v) == nil && v.Info.ID != "" {
				return SessionRef{"grok", v.Info.ID, abs}, true, nil
			}
		}
	}
	if name == "events.jsonl" {
		return SessionRef{"copilot", filepath.Base(filepath.Dir(abs)), abs}, true, nil
	}
	if strings.Contains(filepath.ToSlash(abs), "/agent-transcripts/") && (strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".txt")) {
		return SessionRef{"cursor", strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs)), abs}, true, nil
	}
	if !strings.HasPrefix(name, "session-") && (strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl")) {
		if data, e := readBounded(abs, 64<<10); e == nil {
			first := bytes.SplitN(data, []byte("\n"), 2)[0]
			var header struct {
				SessionID string `json:"sessionId"`
				Type      string `json:"type"`
			}
			if strings.HasSuffix(name, ".jsonl") && json.Unmarshal(first, &header) == nil && header.SessionID != "" && header.Type == "" {
				return SessionRef{"gemini", header.SessionID, abs}, true, nil
			}
			d := json.NewDecoder(bytes.NewReader(data))
			if t, e := d.Token(); e == nil && t == json.Delim('{') {
				id := ""
				typ := ""
				for d.More() {
					key, e := d.Token()
					if e != nil {
						break
					}
					if key == "messages" && id != "" && typ == "" {
						return SessionRef{"gemini", id, abs}, true, nil
					}
					var raw json.RawMessage
					if d.Decode(&raw) != nil {
						break
					}
					if key == "sessionId" {
						json.Unmarshal(raw, &id)
					}
					if key == "type" {
						json.Unmarshal(raw, &typ)
					}
				}
			}
		}
	}
	if strings.HasPrefix(name, "session-") && (strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".jsonl")) {
		data, e := readBounded(abs, 64<<10)
		if e != nil {
			return SessionRef{}, true, e
		}
		// Gemini metadata is the first JSONL record or the leading JSON object fields.
		for _, candidate := range [][]byte{bytes.SplitN(data, []byte("\n"), 2)[0], data} {
			var v struct {
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal(candidate, &v) == nil && v.SessionID != "" {
				return SessionRef{"gemini", v.SessionID, abs}, true, nil
			}
		}
		d := json.NewDecoder(bytes.NewReader(data))
		if t, e := d.Token(); e == nil && t == json.Delim('{') {
			for d.More() {
				k, e := d.Token()
				if e != nil {
					break
				}
				var raw json.RawMessage
				if d.Decode(&raw) != nil {
					break
				}
				if k == "sessionId" {
					var id string
					if json.Unmarshal(raw, &id) == nil && id != "" {
						return SessionRef{"gemini", id, abs}, true, nil
					}
				}
			}
		}
		return SessionRef{}, true, fmt.Errorf("Gemini session metadata not found in first 64 KiB")
	}
	return SessionRef{}, false, nil
}
func readBounded(path string, n int64) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

func extendedMetadata(ctx context.Context, ref SessionRef) (DiscoveredSession, error) {
	if isAdditional(ref.Provider) {
		return additionalMetadata(ctx, ref)
	}
	info, e := os.Stat(ref.File)
	if e != nil {
		return DiscoveredSession{}, e
	}
	v := DiscoveredSession{SessionID: Qualified(ref.Provider, ref.ID), Provider: ref.Provider, File: ref.File, Title: ref.ID, Modified: info.ModTime().UnixMilli()}
	if ref.Provider == "cursor" && strings.Contains(strings.ToLower(ref.File), ".vscdb") {
		return cursorMetadata(ctx, ref)
	}
	if ref.Provider == "grok" {
		if data, e := readBounded(filepath.Join(filepath.Dir(ref.File), "summary.json"), 1<<20); e == nil {
			var s struct {
				Info           struct{ Cwd string }
				GeneratedTitle string `json:"generated_title"`
				Summary        string `json:"session_summary"`
			}
			if json.Unmarshal(data, &s) == nil {
				v.Directory = s.Info.Cwd
				v.Title = s.GeneratedTitle
				if v.Title == "" {
					v.Title = s.Summary
				}
				if v.Title == "" {
					v.Title = ref.ID
				}
				v.Title = Preview(v.Title, 160)
			}
		}
		return v, nil
	}
	if ref.Provider == "gemini" {
		p := filepath.Join(filepath.Dir(filepath.Dir(ref.File)), ".project_root")
		if b, e := readBounded(p, 16<<10); e == nil {
			v.Directory = strings.TrimSpace(string(b))
		}
	}
	data, e := readBounded(ref.File, 64<<10)
	if e != nil {
		return v, e
	}
	if ref.Provider == "copilot" {
		if raw, e := readBounded(filepath.Join(filepath.Dir(ref.File), "workspace.yaml"), 1<<20); e == nil {
			var workspace struct{ ID, Cwd, Name, Summary string }
			if yaml.Unmarshal(raw, &workspace) == nil {
				v.Directory = workspace.Cwd
				if workspace.Name != "" {
					v.Title = Preview(workspace.Name, 160)
				} else if workspace.Summary != "" {
					v.Title = Preview(workspace.Summary, 160)
				}
			}
		}
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 1024), 64<<10)
	for scanner.Scan() {
		var obj map[string]json.RawMessage
		if json.Unmarshal(scanner.Bytes(), &obj) != nil {
			continue
		}
		if ref.Provider == "copilot" {
			var typ string
			json.Unmarshal(obj["type"], &typ)
			var d struct {
				SessionID, Content string
				Context            struct{ Cwd string }
			}
			json.Unmarshal(obj["data"], &d)
			if typ == "session.start" && d.Context.Cwd != "" {
				v.Directory = d.Context.Cwd
			}
			if typ == "user.message" && v.Title == ref.ID {
				v.Title = Preview(d.Content, 160)
			}
		} else {
			var summary string
			json.Unmarshal(obj["summary"], &summary)
			if summary != "" {
				v.Title = Preview(summary, 160)
			}
		}
	}
	return v, nil
}
