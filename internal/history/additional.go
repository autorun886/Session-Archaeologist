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
	"sort"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
)

func isAdditional(p string) bool {
	for _, v := range ExtendedProviders()[4:] {
		if p == v {
			return true
		}
	}
	return false
}
func IsAdditional(p string) bool { return isAdditional(p) }

// DetectNativeSource supplies the dialect when exported JSONL families overlap.
func DetectNativeSource(path, provider string) (SessionRef, error) {
	provider = normalizeProvider(provider)
	if !isAdditional(provider) {
		ref, e := DetectSource(path)
		if e == nil && ref.Provider != provider {
			return SessionRef{}, fmt.Errorf("source provider mismatch")
		}
		return ref, e
	}
	ref, e := additionalIdentity(path, provider)
	if e != nil {
		return ref, e
	}
	if isNativeDB(ref) {
		return SessionRef{}, fmt.Errorf("SQLite holds multiple sessions; use -s %s:ID --source-map %s:ID=PATH", provider, provider)
	}
	return ref, nil
}

func additionalDirs(p, base string) []string {
	switch p {
	case "codebuddy", "workbuddy":
		return []string{filepath.Join(base, "projects")}
	case "kimi", "dsh", "pi", "omp":
		if (p == "pi" || p == "omp") && os.Getenv("PI_CODING_AGENT_SESSION_DIR") != "" && base == AdditionalRoots()[p] {
			return []string{os.Getenv("PI_CODING_AGENT_SESSION_DIR")}
		}
		if p == "pi" {
			if raw, e := readBounded(filepath.Join(base, "settings.json"), 1<<20); e == nil {
				var cfg struct {
					SessionDir string `json:"sessionDir"`
				}
				if json.Unmarshal(raw, &cfg) == nil && cfg.SessionDir != "" {
					return []string{cfg.SessionDir}
				}
			}
		}
		if p == "omp" && base == AdditionalRoots()[p] {
			if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
				root := filepath.Join(xdg, "omp")
				profile := os.Getenv("OMP_PROFILE")
				if profile == "" {
					profile = os.Getenv("PI_PROFILE")
				}
				if profile != "" && profile != "default" && filepath.Base(profile) == profile {
					root = filepath.Join(root, "profiles", profile)
				}
				if _, e := os.Stat(root); e == nil {
					return []string{filepath.Join(root, "sessions")}
				}
			}
		}
		return []string{filepath.Join(base, "sessions")}
	case "hermes":
		return []string{filepath.Join(base, "sessions")}
	case "openclaw":
		return []string{filepath.Join(base, "agents")}
	case "agy":
		dirs := []string{base}
		if base == AdditionalRoots()[p] {
			home, _ := os.UserHomeDir()
			dirs = append(dirs, filepath.Join(home, ".cc-switch", "agy"))
			homes := []string{filepath.Join(home, ".t3")}
			if h := os.Getenv("T3CODE_HOME"); h != "" {
				homes = append(homes, h)
			}
			for _, h := range homes {
				for _, state := range []string{"userdata", "dev"} {
					paths, _ := filepath.Glob(filepath.Join(h, state, "providers", "antigravity", "*", "antigravity-acp"))
					dirs = append(dirs, paths...)
				}
			}
		}
		return dirs
	}
	return nil
}
func walkAdditional(ctx context.Context, p string, roots Roots, visit func(SessionRef) error, warn func(string, error)) error {
	base := providerRoot(p, roots)
	if base == "" {
		return nil
	}
	if p == "mcode" || p == "zcode" || p == "hermes" {
		path := additionalDB(p, base)
		if _, e := os.Stat(path); e == nil {
			if e = walkNativeDB(ctx, p, path, visit); e != nil {
				warn(path, e)
			}
		}
		if p != "hermes" {
			return nil
		}
	}
	// Highest DSH generation wins; migrations leave earlier generations in place.
	chosen := map[string]SessionRef{}
	seen := map[string]bool{}
	agyIndexes := []SessionRef{}
	generation := map[string]int{}
	for _, dir := range additionalDirs(p, base) {
		if !filepath.IsAbs(dir) {
			warn(dir, fmt.Errorf("relative native session directory needs explicit --provider-home"))
			continue
		}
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
				if p == "pi" || p == "omp" || p == "codebuddy" || p == "workbuddy" {
					rel, _ := filepath.Rel(dir, path)
					rel = filepath.ToSlash(rel)
					flat := p == "pi" && filepath.Clean(dir) != filepath.Join(base, "sessions") || p == "omp" && os.Getenv("PI_CODING_AGENT_SESSION_DIR") != "" && base == AdditionalRoots()[p]
					if rel != "." && (flat || strings.Contains(rel, "/")) {
						return filepath.SkipDir
					}
				}
				if d.Name() == "subagents" || d.Name() == "tool-results" {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if p == "agy" && name == "conversation_summaries.db" {
				if e := walkNativeDB(ctx, p, path, func(ref SessionRef) error { agyIndexes = append(agyIndexes, ref); return nil }); e != nil {
					warn(path, e)
				}
				return nil
			}
			match := strings.HasSuffix(name, ".jsonl")
			if p == "hermes" {
				match = match || strings.HasSuffix(name, ".json")
			}
			if p == "dsh" {
				match = strings.HasPrefix(name, "session.v") && (strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".jsonl.zstd"))
			}
			if p == "kimi" {
				match = name == "wire.jsonl" && filepath.Base(filepath.Dir(path)) == "main"
			}
			if p == "agy" {
				match = name == "transcript_full.jsonl"
			}
			if !match {
				return nil
			}
			ref, e := additionalIdentity(path, p)
			if e != nil {
				warn(path, e)
				return nil
			}
			if p == "kimi" {
				var state map[string]json.RawMessage
				for _, s := range []string{filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(path))), "state.json"), filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(path))), "session-meta", "state.json")} {
					if raw, e := readBounded(s, 1<<20); e == nil {
						json.Unmarshal(raw, &state)
						break
					}
				}
				var archived bool
				json.Unmarshal(state["archived"], &archived)
				if archived {
					return nil
				}
			}
			if p == "dsh" {
				n := strings.TrimPrefix(name, "session.v")
				n, _, _ = strings.Cut(n, ".")
				g, _ := strconv.Atoi(n)
				if old, ok := generation[ref.ID]; !ok || g > old || g == old && ref.File > chosen[ref.ID].File {
					generation[ref.ID] = g
					chosen[ref.ID] = ref
				}
				return nil
			}
			seen[ref.ID] = true
			return visit(ref)
		})
		if e != nil {
			return e
		}
	}
	for _, ref := range chosen {
		if e := visit(ref); e != nil {
			return e
		}
	}
	for _, ref := range agyIndexes {
		if !seen[ref.ID] {
			seen[ref.ID] = true
			if e := visit(ref); e != nil {
				return e
			}
		}
	}
	return nil
}

func additionalIdentity(path, p string) (SessionRef, error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return SessionRef{}, e
	}
	id := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(abs), ".jsonl"), ".json")
	switch p {
	case "kimi":
		id = filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(abs))))
	case "agy":
		id = filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(abs))))
	default:
		f, e := os.Open(abs)
		if e != nil {
			return SessionRef{}, e
		}
		defer f.Close()
		var reader io.Reader = f
		var dec *zstd.Decoder
		if strings.HasSuffix(abs, ".zstd") {
			dec, e = zstd.NewReader(f, zstd.WithDecoderMaxMemory(128<<20), zstd.WithDecoderConcurrency(1))
			if e != nil {
				return SessionRef{}, e
			}
			defer dec.Close()
			reader = dec
		}
		scanner := bufio.NewScanner(io.LimitReader(reader, 256<<10))
		scanner.Buffer(make([]byte, 4096), 256<<10)
		for i := 0; i < 8 && scanner.Scan(); i++ {
			var obj map[string]json.RawMessage
			if json.Unmarshal(scanner.Bytes(), &obj) != nil {
				continue
			}
			typ := rawField(obj, "type")
			if v := rawField(obj, "sessionId"); v != "" {
				id = v
				break
			}
			if v := rawField(obj, "session_id"); v != "" {
				id = v
				break
			}
			if typ == "session" || typ == "header" || typ == "init" {
				if v := rawField(obj, "id"); v != "" {
					id = v
				}
				break
			}
		}
	}
	if !opaqueIDPattern.MatchString(id) {
		return SessionRef{}, fmt.Errorf("invalid %s native session ID", p)
	}
	return SessionRef{p, id, abs}, nil
}
func detectAdditional(path string) (SessionRef, bool, error) {
	slash := strings.ToLower(filepath.ToSlash(path))
	p := ""
	switch {
	case strings.HasSuffix(slash, "/wire.jsonl"):
		p = "kimi"
	case strings.HasSuffix(slash, "/transcript_full.jsonl"):
		p = "agy"
	case strings.Contains(filepath.Base(slash), "session.v") && (strings.HasSuffix(slash, ".jsonl") || strings.HasSuffix(slash, ".zstd")):
		p = "dsh"
	default:
		for _, name := range []string{"codebuddy", "workbuddy", "hermes", "openclaw", "pi", "omp"} {
			if strings.Contains(slash, "/."+name+"/") && strings.HasSuffix(slash, ".jsonl") {
				p = name
				break
			}
		}
	}
	if p == "" {
		return SessionRef{}, false, nil
	}
	ref, e := additionalIdentity(path, p)
	return ref, true, e
}
func additionalMetadata(ctx context.Context, ref SessionRef) (DiscoveredSession, error) {
	if isNativeDB(ref) {
		return nativeDBMetadata(ctx, ref)
	}
	info, e := os.Stat(ref.File)
	if e != nil {
		return DiscoveredSession{}, e
	}
	v := DiscoveredSession{SessionID: Qualified(ref.Provider, ref.ID), Provider: ref.Provider, File: ref.File, Title: ref.ID, Modified: info.ModTime().UnixMilli()}
	if ref.Provider == "kimi" {
		dir := filepath.Dir(filepath.Dir(filepath.Dir(ref.File)))
		for _, path := range []string{filepath.Join(dir, "state.json"), filepath.Join(dir, "session-meta", "state.json")} {
			if raw, e := readBounded(path, 1<<20); e == nil {
				var obj map[string]json.RawMessage
				if json.Unmarshal(raw, &obj) == nil {
					v.Title = firstString(obj, "title", "lastPrompt")
					if v.Title == "" {
						v.Title = ref.ID
					}
					v.Directory = firstString(obj, "cwd", "workDir")
					var custom map[string]json.RawMessage
					json.Unmarshal(obj["custom"], &custom)
					if v.Directory == "" {
						v.Directory = rawField(custom, "cwd")
					}
					v.Title = Preview(v.Title, 160)
					break
				}
			}
		}
	}
	f, e := os.Open(ref.File)
	if e != nil {
		return v, e
	}
	defer f.Close()
	var reader io.Reader = f
	if strings.HasSuffix(ref.File, ".zstd") {
		d, e := zstd.NewReader(f, zstd.WithDecoderMaxMemory(128<<20), zstd.WithDecoderConcurrency(1))
		if e != nil {
			return v, e
		}
		defer d.Close()
		reader = d
	}
	s := bufio.NewScanner(io.LimitReader(reader, 256<<10))
	s.Buffer(make([]byte, 4096), 256<<10)
	for s.Scan() {
		if e := ctx.Err(); e != nil {
			return v, e
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(s.Bytes(), &obj) != nil {
			continue
		}
		if cwd := rawField(obj, "cwd"); cwd != "" {
			v.Directory = cwd
		}
		if title := rawField(obj, "aiTitle"); title != "" {
			v.Title = Preview(title, 160)
		}
		if rawField(obj, "role") == "user" && v.Title == ref.ID {
			v.Title = Preview(nativeText(obj["content"]), 160)
		}
		if rawField(obj, "type") == "USER_INPUT" && v.Title == ref.ID {
			v.Title = Preview(nativeText(obj["content"]), 160)
		}
		var m map[string]json.RawMessage
		json.Unmarshal(obj["message"], &m)
		if rawField(m, "role") == "user" && v.Title == ref.ID {
			v.Title = Preview(nativeText(m["content"]), 160)
		}
	}
	return v, nil
}
func ValidateNative(ctx context.Context, ref SessionRef) error {
	if isNativeDB(ref) {
		_, e := nativeDBMetadata(ctx, ref)
		return e
	}
	r, e := additionalIdentity(ref.File, ref.Provider)
	if e != nil {
		return e
	}
	if r.ID != ref.ID {
		return fmt.Errorf("%s session identity mismatch: %s", ref.Provider, r.ID)
	}
	return nil
}

func (n *nativeReader) attachAdditional() error {
	if isNativeDB(n.ref) {
		return n.attachNativeDB()
	}
	if e := ValidateNative(n.ctx, n.ref); e != nil {
		return e
	}
	if n.ref.Provider == "kimi" {
		n.scanStore = func(b *logBuilder) error {
			// Check projections only during a cold catalogue build, never on a cache hit.
			if e := n.scan(func(raw []byte, _ Source) error {
				if bytes.Contains(raw, []byte(`"agent.message.appended"`)) || bytes.Contains(raw, []byte(`"human.agent.message.appended"`)) {
					n.kimiHuman = true
				}
				return nil
			}); e != nil {
				return e
			}
			return n.scan(func(raw []byte, src Source) error {
				if raw == nil {
					n.note(b, "incomplete_tail", "Unfinished Kimi record excluded.", src)
					return nil
				}
				return n.decode(b, raw, src)
			})
		}
	}
	if n.ref.Provider == "agy" {
		n.scanStore = n.scanAgy
	}
	if strings.HasSuffix(n.ref.File, ".zstd") {
		n.scanStore = n.scanCompressed
		var decoder *zstd.Decoder
		var position int64
		n.closeStore = func() {
			if decoder != nil {
				decoder.Close()
			}
		}
		n.readRecord = func(src Source) (json.RawMessage, error) {
			if src.File != n.ref.File || src.ByteOffset < 0 || src.ByteOffset > 128<<20 || src.ByteLength < 0 || src.ByteLength > (128<<20)-src.ByteOffset {
				return nil, fmt.Errorf("invalid compressed source range")
			}
			if e := n.snapshotOK(); e != nil {
				return nil, e
			}
			if decoder == nil || src.ByteOffset < position {
				if decoder != nil {
					decoder.Close()
				}
				var e error
				decoder, e = zstd.NewReader(io.NewSectionReader(n.file, 0, n.size), zstd.WithDecoderMaxMemory(128<<20), zstd.WithDecoderConcurrency(1))
				if e != nil {
					return nil, e
				}
				position = 0
			}
			if _, e := io.CopyN(io.Discard, decoder, src.ByteOffset-position); e != nil {
				return nil, e
			}
			position = src.ByteOffset
			raw := make([]byte, src.ByteLength)
			read, e := io.ReadFull(decoder, raw)
			position += int64(read)
			if e != nil {
				return nil, e
			}
			n.stats.SourceBytes += src.ByteLength
			return pointer(bytes.TrimSpace(raw), src.Pointer)
		}
	}
	return nil
}

func (n *nativeReader) scanAgy(b *logBuilder) error {
	latest := map[int64]Source{}
	if e := n.scan(func(raw []byte, src Source) error {
		if raw == nil {
			return nil
		}
		var obj struct {
			Step *int64 `json:"step_index"`
		}
		if json.Unmarshal(raw, &obj) != nil || obj.Step == nil {
			return nil
		}
		latest[*obj.Step] = src
		return nil
	}); e != nil {
		return e
	}
	if e := n.scan(func(raw []byte, src Source) error {
		if raw == nil {
			n.note(b, "incomplete_tail", "Unfinished Antigravity export record excluded.", src)
			return nil
		}
		var obj struct {
			Step *int64 `json:"step_index"`
		}
		json.Unmarshal(raw, &obj)
		if obj.Step != nil && latest[*obj.Step].ByteOffset != src.ByteOffset {
			m := n.message(b, raw, src, "", "superseded_step", 0)
			b.event(m, m.ID, "superseded_step", "Earlier revision retained as original record", m.Source)
		}
		return nil
	}); e != nil {
		return e
	}
	steps := make([]int64, 0, len(latest))
	for step := range latest {
		steps = append(steps, step)
	}
	sort.Slice(steps, func(i, j int) bool { return steps[i] < steps[j] })
	for _, step := range steps {
		src := latest[step]
		raw, e := n.read(src)
		if e != nil {
			return e
		}
		if e = n.decode(b, raw, src); e != nil {
			return e
		}
	}
	return nil
}
func (n *nativeReader) scanCompressed(b *logBuilder) error {
	d, e := zstd.NewReader(io.NewSectionReader(n.file, 0, n.size), zstd.WithDecoderMaxMemory(128<<20), zstd.WithDecoderConcurrency(1))
	if e != nil {
		return e
	}
	defer d.Close()
	reader := bufio.NewReader(io.LimitReader(d, 128<<20+1))
	var offset, line int64
	for {
		if e := n.ctx.Err(); e != nil {
			return e
		}
		raw, e := reader.ReadBytes('\n')
		line++
		src := Source{Provider: n.ref.Provider, File: n.ref.File, SessionID: b.s.ID, Line: line, Seq: line, ByteOffset: offset, ByteLength: int64(len(raw)), Encoding: "zstd"}
		offset += int64(len(raw))
		if offset > 128<<20 {
			return fmt.Errorf("decoded session exceeds 128 MiB")
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			if json.Valid(bytes.TrimSpace(raw)) {
				if x := n.decode(b, bytes.TrimSpace(raw), src); x != nil {
					return x
				}
			} else if e == io.EOF || e == io.ErrUnexpectedEOF {
				n.note(b, "incomplete_tail", "Incomplete compressed tail excluded.", src)
			} else {
				return fmt.Errorf("malformed compressed JSONL record %d", line)
			}
		}
		if e != nil {
			if e == io.EOF {
				return nil
			}
			if e == io.ErrUnexpectedEOF {
				n.note(b, "incomplete_tail", "Incomplete final compressed frame excluded.", src)
				return nil
			}
			return e
		}
	}
}
