package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"

	"session-archaeologist/internal/cache"
	"session-archaeologist/internal/history"
)

func run(ctx context.Context, args []string, w io.Writer) error {
	jsonConfig := false
	if len(args) > 1 && args[0] == "mcp" && (args[1] == "install" || args[1] == "uninstall") {
		filtered := []string{}
		for _, arg := range args {
			if arg == "--json" {
				jsonConfig = true
			} else {
				filtered = append(filtered, arg)
			}
		}
		args = filtered
	}
	o, err := parse(args)
	if err != nil {
		return err
	}
	if o.Version {
		return writeJSON(w, versionInfo())
	}
	if o.Help || o.Command == "" {
		_, err = io.WriteString(w, help)
		return err
	}
	if o.Command == "mcp" {
		if o.MCPCommand != "" {
			if jsonConfig {
				return configureMCP(ctx, o, w)
			}
			var output bytes.Buffer
			if err := configureMCP(ctx, o, &output); err != nil {
				return err
			}
			var result any
			if err := json.Unmarshal(output.Bytes(), &result); err != nil {
				return err
			}
			return printConfigSummary(w, result)
		}
		return runMCP(ctx, o)
	}
	if o.Command == "doctor" {
		return runDoctor(ctx, o, w)
	}
	return execute(ctx, o, w, nil)
}

// execute is shared by CLI and MCP. Each request owns its source snapshot;
// a supplied manager is reused across requests, while nil creates a CLI cache.
func execute(ctx context.Context, o options, w io.Writer, manager *cache.Manager) error {
	var err error
	if o.Command == "discover" || o.Command == "sessions" && len(o.Sessions) == 0 && len(o.Manifests) == 0 && len(o.SourceFiles) == 0 {
		return discoverSessions(ctx, o, w)
	}
	if o.Command == "cache" {
		manager, e := cache.New(o.CacheSettings.config())
		if e != nil {
			return e
		}
		status, e := manageCache(manager, o.CacheCommand)
		if e != nil {
			return e
		}
		return writeResponse(w, status, o, nil)
	}
	switch o.Command {
	case "sessions", "conversation", "calls", "result", "message", "search", "overview", "context", "coverage", "files", "import":
	default:
		return fmt.Errorf("unknown command %q", o.Command)
	}
	refs, e := resolveInput(&o)
	if e != nil {
		return e
	}
	if len(o.Sessions) == 0 {
		return errors.New("supply at least one session with -s SESSION")
	}
	if o.Command == "import" {
		manifest, e := importSessions(ctx, o, refs)
		if e != nil {
			return e
		}
		return writeResponse(w, manifest, o, nil)
	}

	if o.Command == "calls" && o.Reply == "" && o.User == "" && !o.All {
		if o.MCP {
			return errors.New("sa_calls requires reply, user, or all:true; read sa_conversation for IDs, or retry with all:true and a bounded limit")
		}
		return errors.New("calls requires --reply ENTRY_ID, --user USER_ID or --all")
	}
	if o.Command == "result" && o.Call == "" {
		return errors.New("result requires --call CALL_ID")
	}
	if o.Command == "message" && o.Message == "" {
		return errors.New("message requires --message MESSAGE_ID")
	}
	if o.Command == "search" && o.Query == "" {
		return errors.New("search requires --query TEXT")
	}
	if o.Command == "context" && o.At == "" {
		return errors.New("context requires --at EVENT_ID")
	}
	var cacheError error
	if o.CacheMode == "off" {
		manager = nil
	} else {
		if manager == nil {
			manager, cacheError = cache.New(o.CacheSettings.config())
		}
		if manager != nil {
			manager.Maintain()
		}
	}
	started := time.Now()
	var before runtime.MemStats
	var reader history.Access
	if o.Profile {
		runtime.ReadMemStats(&before)
		defer func() { emitProfile(started, before, reader, manager, cacheError) }()
	}
	sources, err := history.OpenSources(ctx, refs, o.roots(), manager)
	if err != nil {
		return err
	}
	reader = sources
	defer reader.Close()
	var sessions []history.Session
	if o.Command == "result" || o.Command == "message" {
		sessions, err = reader.Selected(o.Command, o.Message, o.Call)
	} else {
		sessions, err = reader.Catalogue()
	}
	if err != nil {
		return err
	}
	var output any
	switch o.Command {
	case "files":
		scope, e := history.ResolveScope(sessions, o.Reply, o.User)
		if e != nil {
			return e
		}
		output = paginate(history.FileOperations(sessions, scope), o.Offset, o.Limit)
	case "overview":
		scope, e := history.ResolveScope(sessions, o.Reply, o.User)
		if e != nil {
			return e
		}
		type row struct {
			history.Overview
			InspectFiles    Action `json:"inspect_files"`
			InspectFailures Action `json:"inspect_failures"`
		}
		items := []row{}
		for _, v := range history.Overviews(sessions, scope) {
			f := withCache(o, options{Command: "files", DB: o.DB, Sessions: []string{v.SessionID}, User: v.UserID, Reply: v.ReplyID, Budget: o.Budget, Limit: 50})
			if f.Reply != "" {
				f.User = ""
			}
			c := f
			c.Command = "calls"
			c.Failed = true
			if c.User == "" && c.Reply == "" {
				c.All = true
			}
			items = append(items, row{v, action(f, "inspect complete structured file inventory"), action(c, "inspect recorded tool failures")})
		}
		output = paginate(items, o.Offset, o.Limit)
	case "context":
		window, e := history.Context(sessions, o.At, o.Before, o.After)
		if e != nil {
			return e
		}
		output = struct {
			page[history.Event]
			Window history.Window `json:"window"`
		}{paginate(window.Events, o.Offset, o.Limit), window}
	case "coverage":
		type coverageRow struct {
			history.CoverageItem
			Inspect *Action `json:"inspect,omitempty"`
		}
		items := []coverageRow{}
		summaries := []history.CoverageSummary{}
		for _, s := range sessions {
			for _, v := range s.Coverage.Items {
				row := coverageRow{CoverageItem: v}
				if v.Kind == "related_session" && v.Exists != nil && *v.Exists {
					n := options{Command: "conversation", DB: o.DB, Sessions: []string{v.ID}, Budget: o.Budget, Limit: 50}
					a := action(withCache(o, n), "inspect related session explicitly")
					row.Inspect = &a
				}
				if v.Kind == "truncated_result" || v.Kind == "nontext_content" {
					a := readAction(o, v.SessionID, v.ID, "raw", 0, "", true)
					row.Inspect = &a
				}
				if v.Kind == "user_attachments" {
					a := readAction(o, v.SessionID, v.ID, "raw", 0, "", false)
					row.Inspect = &a
				}
				items = append(items, row)
			}
			summaries = append(summaries, s.Coverage.Summary)
		}
		output = struct {
			page[coverageRow]
			Summaries []history.CoverageSummary `json:"summaries"`
			Notes     []string                  `json:"notes"`
		}{paginate(items, o.Offset, o.Limit), summaries, []string{"Inventory covers structured references only; references embedded in arbitrary text are not inferred.", "Selected sources are not a record of what the agent has read.", "Sequence gaps do not establish deletion; compaction summaries do not replace original records."}}
	case "sessions":
		type overview struct {
			history.Session
			Messages    int `json:"messages"`
			Entries     int `json:"conversation_entries"`
			Calls       int `json:"calls"`
			Compactions int `json:"compactions"`
			Unassigned  int `json:"unassigned_calls"`
		}
		items := []overview{}
		for _, s := range sessions {
			v := overview{Session: s, Messages: len(s.Messages), Entries: len(s.Conversation), Calls: len(s.Calls)}
			for _, m := range s.Messages {
				if m.Type == "compaction" {
					v.Compactions++
				}
			}
			for _, c := range s.Calls {
				if c.ReplyID == "" {
					v.Unassigned++
				}
			}
			items = append(items, v)
		}
		output = paginate(items, o.Offset, o.Limit)
	case "conversation":
		items := []history.Entry{}
		for _, s := range sessions {
			for _, e := range s.Conversation {
				if o.Directory && e.Role != "user" {
					continue
				}
				if !o.CallIDs {
					e.CallIDs = nil
				}
				items = append(items, e)
			}
		}
		p := paginate(items, o.Offset, o.Limit)
		calls := []history.Call{}
		if o.CallIDs {
			for _, s := range sessions {
				calls = append(calls, s.Calls...)
			}
		}
		if e := reader.HydrateEntries(p.Items, calls, o.CallIDs); e != nil {
			return e
		}
		if o.Directory {
			for i := range p.Items {
				runes := []rune(p.Items[i].Text)
				if len(runes) > 240 {
					p.Items[i].Text = string(runes[:240]) + "…"
				}
			}
		}
		output = p
	case "calls":
		items := []history.Call{}
		scope, e := history.ResolveScope(sessions, o.Reply, o.User)
		if e != nil {
			return e
		}
		for _, s := range sessions {
			for _, c := range s.Calls {
				if !scope.Contains(c) {
					continue
				}
				if o.Status != "" && c.Status != o.Status {
					continue
				}
				if o.Failed && !c.Failed() {
					continue
				}
				if o.Tool != "" && c.Tool != o.Tool {
					continue
				}
				items = append(items, c)
			}
		}
		if o.Path != "" {
			filtered := []history.Call{}
			if e := reader.ForEachCall(items, true, func(c history.Call) error {
				if strings.Contains(string(c.Input), o.Path) || strings.Contains(unescape(c.Input), o.Path) {
					c.Input = nil
					filtered = append(filtered, c)
				}
				return nil
			}); e != nil {
				return e
			}
			items = filtered
		}
		p := paginate(items, o.Offset, o.Limit)
		rows := []callListing{}
		for _, c := range p.Items {
			if o.FullInput {
				if e := reader.HydrateCall(&c, true); e != nil {
					return e
				}
			}
			rows = append(rows, listCall(c, o.FullInput))
		}
		output = page[callListing]{rows, p.Total, p.Offset, p.Next}
	case "result", "message":
		items := []any{}
		for _, s := range sessions {
			if o.Command == "result" {
				for _, c := range s.Calls {
					if c.ID == o.Call || c.NativeID == o.Call {
						switch o.View {
						case "output":
							items = append(items, outputView(c, o))
						case "input":
							src := c.Source
							if c.InputPointer != "" {
								src.Pointer = c.InputPointer
							} else {
								src.Pointer += "/state/input"
							}
							items = append(items, evidence(s.ID, c.ID, src, c.Input, o))
						case "search":
							items = append(items, textView(s.ID, c.ID, c.Source, unescape(c.RawPart()), "search", o))
						case "input-text":
							items = append(items, textView(s.ID, c.ID, c.Source, unescape(c.Input), "input-text", o))
						default:
							items = append(items, evidence(s.ID, c.ID, c.Source, c.RawPart(), o))
						}
					}
				}
			} else {
				for _, m := range s.Messages {
					if m.ID == o.Message {
						if o.View == "search" {
							items = append(items, textView(s.ID, m.ID, m.Source, unescape(m.Raw), "search", o))
						} else {
							items = append(items, evidence(s.ID, m.ID, m.Source, m.Raw, o))
						}
					}
				}
			}
		}
		if len(items) != 1 {
			return fmt.Errorf("evidence selector resolves to %d records; use an exact ID and one session", len(items))
		}
		output = items[0]
	case "search":
		output, err = searchWithReader(reader, sessions, o)
		if err != nil {
			return err
		}
	}
	// Output can block on a slow consumer; release the source read snapshot first.
	reader.Close()
	return writeResponse(w, output, o, sessions)
}
