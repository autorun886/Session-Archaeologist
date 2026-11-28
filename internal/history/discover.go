package history

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// DiscoveredSession contains navigation metadata, never complete message bodies.
type DiscoveredSession struct {
	SessionID string `json:"session_id"`
	Provider  string `json:"provider"`
	Title     string `json:"title"`
	Directory string `json:"directory,omitempty"`
	File      string `json:"file,omitempty"`
	Modified  int64  `json:"modified_ms"`
}
type DiscoveryWarning struct {
	Provider string `json:"provider"`
	Path     string `json:"path"`
	Detail   string `json:"detail"`
}
type DiscoveryOptions struct {
	Provider, Project, Query string
	Recent                   int
}

func Discover(ctx context.Context, roots Roots, o DiscoveryOptions) ([]DiscoveredSession, []DiscoveryWarning, error) {
	o.Provider = normalizeProvider(o.Provider)
	if o.Provider != "" && o.Provider != "opencode" && o.Provider != "codex" && o.Provider != "claude" && !isExtendedProvider(o.Provider) {
		return nil, nil, fmt.Errorf("provider must be opencode, codex, claude, cursor, copilot, gemini or grok")
	}
	items := []DiscoveredSession{}
	warnings := []DiscoveryWarning{}
	warn := func(provider, path string, err error) {
		warnings = append(warnings, DiscoveryWarning{provider, path, err.Error()})
	}
	accept := func(v DiscoveredSession) {
		if o.Project != "" && !withinProject(v.Directory, o.Project) {
			return
		}
		if o.Query != "" && !strings.Contains(strings.ToLower(v.Title+" "+v.SessionID), strings.ToLower(o.Query)) {
			return
		}
		items = append(items, v)
	}
	if o.Provider == "" || o.Provider == "opencode" {
		if _, err := os.Stat(roots.DB); err == nil {
			rows, e := discoverOpenCode(ctx, roots.DB)
			if e != nil {
				warn("opencode", roots.DB, e)
			} else {
				for _, v := range rows {
					accept(v)
				}
			}
		} else if !os.IsNotExist(err) {
			warn("opencode", roots.DB, err)
		}
	}
	for _, provider := range []string{"codex", "claude"} {
		if o.Provider != "" && o.Provider != provider {
			continue
		}
		base, dirs := roots.Codex, []string{"sessions", "archived_sessions"}
		if provider == "claude" {
			base, dirs = roots.Claude, []string{"projects"}
		}
		for _, dir := range dirs {
			root := filepath.Join(base, dir)
			if _, err := os.Stat(root); os.IsNotExist(err) {
				continue
			}
			e := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if e := ctx.Err(); e != nil {
					return e
				}
				if err != nil {
					warn(provider, path, err)
					if d != nil && d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.Type()&os.ModeSymlink != 0 {
					return nil
				}
				if d.IsDir() {
					if d.Name() == "subagents" {
						return filepath.SkipDir
					}
					return nil
				}
				name := strings.ToLower(d.Name())
				if len(name) < 42 || !strings.HasSuffix(name, ".jsonl") {
					return nil
				}
				id := name[len(name)-42 : len(name)-6]
				if !uuidPattern.MatchString(id) {
					return nil
				}
				info, e := d.Info()
				if e != nil {
					warn(provider, path, e)
					return nil
				}
				if !info.Mode().IsRegular() {
					return nil
				}
				v, e := discoverLog(path, provider, id)
				if e != nil {
					warn(provider, path, e)
					return nil
				}
				v.Modified = info.ModTime().UnixMilli()
				accept(v)
				return nil
			})
			if e != nil {
				return nil, warnings, e
			}
		}
	}
	for _, provider := range []string{"cursor", "copilot", "gemini", "grok"} {
		if o.Provider != "" && o.Provider != provider {
			continue
		}
		e := walkProvider(ctx, provider, roots, func(ref SessionRef) error {
			v, e := extendedMetadata(ctx, ref)
			if e != nil {
				warn(provider, ref.File, e)
			} else {
				accept(v)
			}
			return nil
		}, func(path string, e error) { warn(provider, path, e) })
		if e != nil {
			return nil, warnings, e
		}
	}
	if e := ctx.Err(); e != nil {
		return nil, warnings, e
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Modified != items[j].Modified {
			return items[i].Modified > items[j].Modified
		}
		if items[i].SessionID != items[j].SessionID {
			return items[i].SessionID < items[j].SessionID
		}
		return items[i].File < items[j].File
	})
	if o.Recent > 0 && len(items) > o.Recent {
		items = items[:o.Recent]
	}
	return items, warnings, nil
}

func withinProject(directory, project string) bool {
	if directory == "" {
		return false
	}
	clean := func(s string) string {
		s = strings.ReplaceAll(s, "\\", "/")
		if !strings.Contains(s, ":") {
			if abs, e := filepath.Abs(s); e == nil {
				s = filepath.ToSlash(abs)
			}
		}
		if runtime.GOOS == "windows" || strings.Contains(s, ":") {
			s = strings.ToLower(s)
		}
		return strings.TrimSuffix(s, "/")
	}
	d, p := clean(directory), clean(project)
	return d == p || strings.HasPrefix(d, p+"/")
}

func discoverOpenCode(ctx context.Context, path string) ([]DiscoveredSession, error) {
	s, e := Open(path)
	if e != nil {
		return nil, e
	}
	defer s.Close()
	columns, e := s.db.QueryContext(ctx, "PRAGMA table_info(session_v2)")
	if e != nil {
		return nil, e
	}
	timeColumn := "coalesce((SELECT max(time_created) FROM session_message WHERE session_id=session_v2.id),0)"
	for columns.Next() {
		var cid, notnull, pk int
		var name, typ string
		var def sql.NullString
		if e = columns.Scan(&cid, &name, &typ, &notnull, &def, &pk); e != nil {
			columns.Close()
			return nil, e
		}
		if name == "time_updated" {
			timeColumn = "coalesce(time_updated,0)"
		}
	}
	e = columns.Err()
	columns.Close()
	if e != nil {
		return nil, e
	}
	rows, e := s.db.QueryContext(ctx, `SELECT id,coalesce(title,''),coalesce(directory,''),`+timeColumn+` FROM session_v2`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []DiscoveredSession{}
	for rows.Next() {
		v := DiscoveredSession{Provider: "opencode"}
		if e = rows.Scan(&v.SessionID, &v.Title, &v.Directory, &v.Modified); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func discoverLog(path, provider, id string) (DiscoveredSession, error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return DiscoveredSession{}, e
	}
	v := DiscoveredSession{SessionID: Qualified(provider, id), Provider: provider, File: abs, Title: id}
	f, e := os.Open(path)
	if e != nil {
		return v, e
	}
	defer f.Close()
	// Read at most 64 KiB of metadata/first-message text, including for huge lines.
	r := bufio.NewReader(io.LimitReader(f, 64<<10))
	for n := 0; n < 24; n++ {
		line, re := r.ReadBytes('\n')
		line = bytes.TrimPrefix(line, []byte{0xef, 0xbb, 0xbf})
		var record struct {
			Type, SessionID, Cwd, Summary string
			Payload                       struct {
				Type, ID, Cwd, Role string
				Content             []struct{ Text string }
			}
			Message struct{ Content json.RawMessage }
		}
		if json.Unmarshal(line, &record) == nil {
			if record.Cwd != "" {
				v.Directory = record.Cwd
			}
			if record.Payload.Cwd != "" {
				v.Directory = record.Payload.Cwd
			}
			if provider == "codex" && record.Type == "session_meta" && record.Payload.ID != "" && !strings.EqualFold(record.Payload.ID, id) {
				return v, fmt.Errorf("filename and session metadata IDs disagree")
			}
			if record.SessionID != "" && !strings.EqualFold(record.SessionID, id) {
				return v, fmt.Errorf("filename and session metadata IDs disagree")
			}
			if record.Summary != "" {
				v.Title = Preview(record.Summary, 160)
			}
			if v.Title == id && record.Payload.Role == "user" {
				for _, c := range record.Payload.Content {
					if c.Text != "" {
						v.Title = Preview(c.Text, 160)
						break
					}
				}
			}
			if v.Title == id && record.Type == "user" {
				var text string
				if json.Unmarshal(record.Message.Content, &text) == nil && text != "" {
					v.Title = Preview(text, 160)
				}
			}
		}
		if re != nil {
			break
		}
	}
	return v, nil
}
