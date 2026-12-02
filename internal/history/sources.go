package history

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"session-archaeologist/internal/cache"
)

type Roots struct {
	Additional                    map[string]string
	DB, Codex, Claude             string
	Cursor, Copilot, Gemini, Grok string
	Files                         map[string]string
}
type SessionRef struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	File     string `json:"file,omitempty"`
}
type Manifest struct {
	Version    int          `json:"manifest_version"`
	Sessions   []SessionRef `json:"sessions"`
	OpenCodeDB string       `json:"opencode_db,omitempty"`
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func NormalizeSelector(selector string) (string, error) {
	fields := strings.Fields(strings.TrimSpace(selector))
	if len(fields) == 3 && ((fields[0] == "codex" && fields[1] == "resume") || (fields[0] == "claude" && fields[1] == "--resume") || (fields[0] == "opencode" && fields[1] == "-s")) {
		return NormalizeSelector(fields[0] + ":" + fields[2])
	}
	p, id, qualified := strings.Cut(selector, ":")
	p = normalizeProvider(p)
	if qualified && isExtendedProvider(p) {
		if !opaqueIDPattern.MatchString(id) {
			return "", fmt.Errorf("invalid %s session ID %q", p, id)
		}
		if uuidPattern.MatchString(id) {
			id = strings.ToLower(id)
		}
		return p + ":" + id, nil
	}
	if !qualified {
		id = selector
		p = ""
	}
	if strings.HasPrefix(id, "ses_") {
		if qualified && p != "opencode" {
			return "", fmt.Errorf("provider/session mismatch %s", selector)
		}
		return id, nil
	}
	if !uuidPattern.MatchString(id) {
		return "", fmt.Errorf("invalid session selector %q", selector)
	}
	if qualified && p != "codex" && p != "claude" {
		return "", fmt.Errorf("unknown provider %s", p)
	}
	id = strings.ToLower(id)
	if p != "" {
		return p + ":" + id, nil
	}
	return id, nil
}
func Qualified(provider, id string) string {
	if provider == "opencode" {
		return id
	}
	return provider + ":" + id
}

func ResolveSources(ids []string, roots Roots) ([]SessionRef, error) {
	var extended, legacy []string
	for _, selector := range ids {
		p, _, _ := strings.Cut(selector, ":")
		if isExtendedProvider(normalizeProvider(p)) {
			extended = append(extended, selector)
		} else {
			legacy = append(legacy, selector)
		}
	}
	if len(extended) > 0 {
		old, e := ResolveSources(legacy, roots)
		if e != nil {
			return nil, e
		}
		byID := map[string]SessionRef{}
		for _, r := range old {
			byID[Qualified(r.Provider, r.ID)] = r
		}
		for _, selector := range extended {
			n, e := NormalizeSelector(selector)
			if e != nil {
				return nil, e
			}
			p, id, _ := strings.Cut(n, ":")
			r, e := resolveExtended(p, id, roots)
			if e != nil {
				return nil, e
			}
			byID[n] = r
		}
		out := []SessionRef{}
		seen := map[string]bool{}
		for _, selector := range ids {
			n, e := NormalizeSelector(selector)
			if e != nil {
				return nil, e
			}
			if r, ok := byID[n]; ok && !seen[n] {
				out = append(out, r)
				seen[n] = true
			} else if uuidPattern.MatchString(n) {
				for _, r := range old {
					key := Qualified(r.Provider, r.ID)
					if r.ID == n && !seen[key] {
						out = append(out, r)
						seen[key] = true
					}
				}
			}
		}
		return out, nil
	}
	var out []SessionRef
	seen := map[string]bool{}
	wanted := map[string]bool{}
	for _, selector := range ids {
		n, e := NormalizeSelector(selector)
		if e != nil {
			return nil, e
		}
		if strings.HasPrefix(n, "ses_") {
			continue
		}
		p, id, explicit := strings.Cut(n, ":")
		if explicit {
			wanted[Qualified(p, id)] = true
		} else {
			wanted[Qualified("codex", n)] = true
			wanted[Qualified("claude", n)] = true
		}
	}
	scanned := map[string]bool{}
	discovered := map[string][]SessionRef{}
	for _, selector := range ids {
		n, e := NormalizeSelector(selector)
		if e != nil {
			return nil, e
		}
		if strings.HasPrefix(n, "ses_") {
			if !seen[n] {
				out = append(out, SessionRef{Provider: "opencode", ID: n})
				seen[n] = true
			}
			continue
		}
		p, id, explicit := strings.Cut(n, ":")
		if !explicit {
			id = n
		}
		var found []SessionRef
		providers := []string{"codex", "claude"}
		if explicit {
			providers = []string{p}
		}
		for _, provider := range providers {
			key := Qualified(provider, id)
			if file := roots.Files[key]; file != "" {
				abs, e := filepath.Abs(file)
				if e != nil {
					return nil, e
				}
				if _, e = os.Stat(abs); e != nil {
					return nil, e
				}
				found = append(found, SessionRef{provider, id, abs})
				continue
			}
			if scanned[provider] {
				found = append(found, discovered[key]...)
				continue
			}
			scanned[provider] = true
			base := roots.Claude
			dirs := []string{"projects"}
			if provider == "codex" {
				base = roots.Codex
				dirs = []string{"sessions", "archived_sessions"}
			}
			for _, dir := range dirs {
				root := filepath.Join(base, dir)
				if _, e := os.Stat(root); os.IsNotExist(e) {
					continue
				}
				e := filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
					if e != nil {
						return e
					}
					if d.Type()&os.ModeSymlink != 0 {
						if d.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
					if d.IsDir() {
						return nil
					}
					name := strings.ToLower(d.Name())
					if len(name) >= 42 && strings.HasSuffix(name, ".jsonl") && wanted[Qualified(provider, name[len(name)-42:len(name)-6])] {
						abs, e := filepath.Abs(path)
						if e != nil {
							return e
						}
						matched := name[len(name)-42 : len(name)-6]
						matchedKey := Qualified(provider, matched)
						discovered[matchedKey] = append(discovered[matchedKey], SessionRef{provider, matched, abs})
					}
					return nil
				})
				if e != nil {
					return nil, e
				}
			}
			found = append(found, discovered[key]...)
		}
		if len(found) != 1 {
			return nil, fmt.Errorf("session %s resolves to %d source files; qualify its provider or use --source/--manifest", selector, len(found))
		}
		key := Qualified(found[0].Provider, found[0].ID)
		if !seen[key] {
			seen[key] = true
			out = append(out, found[0])
		}
	}
	return out, nil
}

func DetectSource(path string) (SessionRef, error) {
	if r, matched, e := detectExtended(path); matched {
		return r, e
	}
	abs, e := filepath.Abs(path)
	if e != nil {
		return SessionRef{}, e
	}
	f, e := os.Open(abs)
	if e != nil {
		return SessionRef{}, e
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for i := 0; i < 100; i++ {
		line, re := r.ReadBytes('\n')
		if i == 0 {
			line = bytes.TrimPrefix(line, []byte{0xef, 0xbb, 0xbf})
		}
		if len(line) > 0 {
			var j struct {
				Type      string `json:"type"`
				SessionID string `json:"sessionId"`
				Payload   struct {
					ID        string `json:"id"`
					SessionID string `json:"session_id"`
				} `json:"payload"`
			}
			if json.Unmarshal(line, &j) == nil {
				if j.Type == "session_meta" {
					id := j.Payload.ID
					if id == "" {
						id = j.Payload.SessionID
					}
					if uuidPattern.MatchString(id) {
						return SessionRef{"codex", strings.ToLower(id), abs}, nil
					}
				}
				if uuidPattern.MatchString(j.SessionID) {
					return SessionRef{"claude", strings.ToLower(j.SessionID), abs}, nil
				}
			}
		}
		if re != nil {
			break
		}
	}
	return SessionRef{}, fmt.Errorf("unrecognized Codex/Claude JSONL source %s", path)
}

type Sources struct {
	readers   []Access
	bySession map[string]Access
	stores    []*Store
	order     []string
}

func OpenSources(ctx context.Context, refs []SessionRef, roots Roots, c *cache.Manager) (*Sources, error) {
	s := &Sources{bySession: map[string]Access{}}
	for _, ref := range refs {
		s.order = append(s.order, Qualified(ref.Provider, ref.ID))
	}
	var openIDs []string
	for _, ref := range refs {
		if ref.Provider == "opencode" {
			openIDs = append(openIDs, ref.ID)
		}
	}
	if len(openIDs) > 0 {
		store, e := Open(roots.DB)
		if e != nil {
			return nil, e
		}
		s.stores = append(s.stores, store)
		r, e := store.Begin(ctx, openIDs, c)
		if e != nil {
			s.Close()
			return nil, e
		}
		s.readers = append(s.readers, r)
		for _, id := range openIDs {
			s.bySession[id] = r
		}
	}
	for _, ref := range refs {
		if ref.Provider == "opencode" {
			continue
		}
		if isExtendedProvider(ref.Provider) {
			r, e := openNative(ctx, ref, c)
			if e != nil {
				s.Close()
				return nil, e
			}
			s.readers = append(s.readers, r)
			s.bySession[Qualified(ref.Provider, ref.ID)] = r
			continue
		}
		r, e := OpenLog(ctx, ref, c)
		if e != nil {
			s.Close()
			return nil, e
		}
		s.readers = append(s.readers, r)
		s.bySession[Qualified(ref.Provider, ref.ID)] = r
	}
	return s, nil
}
func (s *Sources) Close() {
	for _, r := range s.readers {
		r.Close()
	}
	for _, store := range s.stores {
		store.Close()
	}
}
func (s *Sources) Metrics() ReadStats {
	v := ReadStats{Mode: "mixed_sources"}
	for _, r := range s.readers {
		n := r.Metrics()
		v.DecodedMessages += n.DecodedMessages
		v.SourceBytes += n.SourceBytes
		v.CacheBytes += n.CacheBytes
		v.SnapshotChanged = v.SnapshotChanged || n.SnapshotChanged
		v.CacheWritesSkipped += n.CacheWritesSkipped
		v.CacheDecodeMisses += n.CacheDecodeMisses
		if len(s.readers) == 1 {
			v.Mode = n.Mode
		}
	}
	return v
}
func (s *Sources) Catalogue() ([]Session, error) {
	out := []Session{}
	for _, r := range s.readers {
		ss, e := r.Catalogue()
		if e != nil {
			return nil, e
		}
		out = append(out, ss...)
	}
	return s.ordered(out), nil
}
func (s *Sources) Selected(command, mid, cid string) ([]Session, error) {
	out := []Session{}
	for _, r := range s.readers {
		ss, e := r.Selected(command, mid, cid)
		if e != nil {
			return nil, e
		}
		out = append(out, ss...)
	}
	return s.ordered(out), nil
}

func (s *Sources) ordered(ss []Session) []Session {
	byID := map[string]Session{}
	for _, v := range ss {
		if v.Provider == "" {
			v.Provider = "opencode"
		}
		byID[v.ID] = v
	}
	out := []Session{}
	for _, id := range s.order {
		if v, ok := byID[id]; ok {
			out = append(out, v)
		}
	}
	return out
}
func (s *Sources) HydrateEntries(entries []Entry, calls []Call, ids bool) error {
	for i := range entries {
		r := s.bySession[entries[i].SessionID]
		if r == nil {
			return fmt.Errorf("source reader missing")
		}
		if e := r.HydrateEntries(entries[i:i+1], calls, ids); e != nil {
			return e
		}
	}
	return nil
}
func (s *Sources) HydrateCall(c *Call, input bool) error {
	r := s.bySession[c.SessionID]
	if r == nil {
		return fmt.Errorf("source reader missing")
	}
	return r.HydrateCall(c, input)
}
func (s *Sources) ForEachMessage(id, typ, mid string, f func(Message) error) error {
	r := s.bySession[id]
	if r == nil {
		return fmt.Errorf("source reader missing")
	}
	return r.ForEachMessage(id, typ, mid, f)
}
func (s *Sources) ForEachCall(calls []Call, input bool, f func(Call) error) error {
	for i := 0; i < len(calls); {
		r := s.bySession[calls[i].SessionID]
		j := i + 1
		for j < len(calls) && s.bySession[calls[j].SessionID] == r {
			j++
		}
		if r == nil {
			return fmt.Errorf("source reader missing")
		}
		if e := r.ForEachCall(calls[i:j], input, f); e != nil {
			return e
		}
		i = j
	}
	return nil
}
