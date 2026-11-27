package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"session-archaeologist/internal/history"
)

type SourceSettings struct {
	CodexHome, ClaudeHome  string
	SourceFiles, Manifests []string
	SourceMap              map[string]string
	Out                    string
	DBExplicit             bool
}

func sourceDefaults() SourceSettings {
	home, _ := os.UserHomeDir()
	codex := os.Getenv("CODEX_HOME")
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	claude := os.Getenv("CLAUDE_CONFIG_DIR")
	if claude == "" {
		claude = filepath.Join(home, ".claude")
	}
	return SourceSettings{CodexHome: codex, ClaudeHome: claude, SourceMap: map[string]string{}}
}
func selectionCommand(fields []string) (string, bool) {
	if len(fields) != 3 {
		return "", false
	}
	switch fields[0] {
	case "opencode", "opencode.exe":
		if fields[1] == "-s" || fields[1] == "--session" {
			return fields[2], true
		}
	case "codex", "codex.exe":
		if fields[1] == "resume" {
			return "codex:" + fields[2], true
		}
	case "claude", "claude.exe":
		if fields[1] == "--resume" {
			return "claude:" + fields[2], true
		}
	}
	return "", false
}
func resolveInput(o *options) ([]history.SessionRef, error) {
	if o.SourceMap == nil {
		o.SourceMap = map[string]string{}
	}
	explicit := map[string]bool{}
	for id := range o.SourceMap {
		explicit[id] = true
	}
	for _, path := range o.Manifests {
		data, e := os.ReadFile(path)
		if e != nil {
			return nil, e
		}
		var m history.Manifest
		if e = json.Unmarshal(data, &m); e != nil {
			return nil, e
		}
		if m.Version != 1 {
			return nil, fmt.Errorf("unsupported manifest version")
		}
		if m.OpenCodeDB != "" && !o.DBExplicit {
			o.DB = m.OpenCodeDB
			if !filepath.IsAbs(o.DB) {
				o.DB = filepath.Join(filepath.Dir(path), o.DB)
			}
		}
		for _, ref := range m.Sessions {
			id := history.Qualified(ref.Provider, ref.ID)
			o.Sessions = append(o.Sessions, id)
			if ref.File != "" {
				if explicit[id] {
					continue
				}
				file := ref.File
				if !filepath.IsAbs(file) {
					file = filepath.Join(filepath.Dir(path), file)
				}
				if old, ok := o.SourceMap[id]; ok {
					a, _ := filepath.Abs(old)
					b, _ := filepath.Abs(file)
					if !sameSource(a, b) {
						return nil, fmt.Errorf("multiple source paths for %s", id)
					}
				}
				o.SourceMap[id] = file
			}
		}
	}
	for _, path := range o.SourceFiles {
		ref, e := history.DetectSource(path)
		if e != nil {
			return nil, e
		}
		id := history.Qualified(ref.Provider, ref.ID)
		o.Sessions = append(o.Sessions, id)
		if explicit[id] {
			continue
		}
		if old, ok := o.SourceMap[id]; ok {
			a, _ := filepath.Abs(old)
			if !sameSource(a, ref.File) {
				return nil, fmt.Errorf("multiple source paths for %s", id)
			}
		}
		o.SourceMap[id] = ref.File
	}
	roots := history.Roots{DB: o.DB, Codex: o.CodexHome, Claude: o.ClaudeHome, Files: o.SourceMap}
	refs, e := history.ResolveSources(o.Sessions, roots)
	if e != nil {
		return nil, e
	}
	o.Sessions = nil
	for _, ref := range refs {
		id := history.Qualified(ref.Provider, ref.ID)
		o.Sessions = append(o.Sessions, id)
		if ref.File != "" {
			o.SourceMap[id] = ref.File
		}
	}
	o.SourceFiles = nil
	o.Manifests = nil
	return refs, nil
}
func sourceMapArgument(value string) (string, string, error) {
	id, path, ok := strings.Cut(value, "=")
	if !ok || path == "" {
		return "", "", fmt.Errorf("--source-map expects provider:ID=PATH")
	}
	id, e := history.NormalizeSelector(id)
	if e == nil && !strings.HasPrefix(id, "codex:") && !strings.HasPrefix(id, "claude:") {
		e = fmt.Errorf("--source-map requires codex:UUID or claude:UUID")
	}
	return id, path, e
}

func sameSource(a, b string) bool {
	if a == b {
		return true
	}
	ai, ae := os.Stat(a)
	bi, be := os.Stat(b)
	return ae == nil && be == nil && os.SameFile(ai, bi)
}

func writeManifest(path string, m history.Manifest) error {
	abs, e := filepath.Abs(path)
	if e != nil {
		return e
	}
	if !strings.EqualFold(filepath.Ext(abs), ".json") {
		return fmt.Errorf("manifest output must use .json")
	}
	protected := []string{m.OpenCodeDB}
	for _, ref := range m.Sessions {
		protected = append(protected, ref.File)
	}
	for _, source := range protected {
		if source == "" {
			continue
		}
		s, _ := filepath.Abs(source)
		if strings.EqualFold(abs, s) {
			return fmt.Errorf("manifest output overlaps original history")
		}
		a, ae := os.Stat(abs)
		b, be := os.Stat(s)
		if ae == nil && be == nil && os.SameFile(a, b) {
			return fmt.Errorf("manifest output aliases original history")
		}
	}
	data, e := encodeJSON(m)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(abs), 0755); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(abs), ".sa-manifest-")
	if e != nil {
		return e
	}
	temp := f.Name()
	defer os.Remove(temp)
	_, e = f.Write(data)
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Rename(temp, abs)
}

// importSessions validates source identities before returning or saving references.
func importSessions(ctx context.Context, o options, refs []history.SessionRef) (history.Manifest, error) {
	manifest := history.Manifest{Version: 1, Sessions: refs}
	var oc []string
	for _, ref := range refs {
		if ref.Provider == "opencode" {
			oc = append(oc, ref.ID)
		} else {
			detected, e := history.DetectSource(ref.File)
			if e != nil {
				return history.Manifest{}, e
			}
			if detected.ID != ref.ID || detected.Provider != ref.Provider {
				return history.Manifest{}, fmt.Errorf("session manifest identity mismatch")
			}
		}
	}
	if len(oc) > 0 {
		store, e := history.Open(o.DB)
		if e != nil {
			return history.Manifest{}, e
		}
		view, e := store.Begin(ctx, oc, nil)
		if e != nil {
			store.Close()
			return history.Manifest{}, e
		}
		view.Close()
		store.Close()
		manifest.OpenCodeDB, _ = filepath.Abs(o.DB)
	}
	if o.Out != "" {
		if e := writeManifest(o.Out, manifest); e != nil {
			return history.Manifest{}, e
		}
	}
	return manifest, nil
}
