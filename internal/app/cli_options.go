package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"session-archaeologist/internal/history"
)

const help = `Session Archaeologist — OpenCode / Codex / Claude Code history CLI

Usage:
  sa <command> -s SESSION [-s SESSION ...] [options]
  sa conversation opencode -s SESSION opencode -s SESSION
  sa conversation "opencode -s SESSION" "opencode -s SESSION"
  sa conversation "codex resume UUID" "claude --resume UUID" "opencode -s SESSION"

Commands:
  mcp            Run the stdio MCP server (stdout is protocol-only)
  sessions       Session metadata, record counts and unassigned calls
  conversation   User/assistant text and compaction markers (no tool output)
  calls          Calls before --reply, during --user, or all with --all
  result         Complete original tool part selected by --call CALL_ID
  message        Complete original record selected by --message MESSAGE_ID
  search         Literal/regex search across original messages, or tool parts
  overview       Per-request execution counts, recorded issues and file operations
  context        Events around --at EVENT_ID (or a message/native call ID)
  coverage       Source boundaries, related sessions and unexpanded resources
  files          Structured file operations, scoped with --user/--reply
  cache status|prune|clear  Inspect or clean only this tool's disposable cache
  import         Resolve multiple sessions; save a reusable manifest with --out

Options (accepted before or after the command):
  -s, --session ID       Repeat or supply comma-separated IDs
  --db PATH             OpenCode SQLite database (read-only)
  --codex-home PATH     Codex root (default CODEX_HOME or ~/.codex)
  --claude-home PATH    Claude root (default CLAUDE_CONFIG_DIR or ~/.claude)
  --source PATH         Add a Codex/Claude JSONL file (repeatable)
  --manifest PATH       Add a saved session manifest (repeatable)
  --source-map ID=PATH  Override a selected JSONL source without adding sessions
  --out PATH            Write a complete session manifest (import only)
  --reply ID            Conversation entry ID; message ID if unambiguous
  --user ID             Calls during one user request, including unanswered ones
  --call ID             Call entry ID or native tool-call ID
  --message ID          Original message ID
  --query TEXT          Search text (case-insensitive by default)
  --regex               Interpret query as Go regular expression
  --case-sensitive      Case-sensitive search
  --tool NAME           Exact tool-name filter for calls/search
  --status STATUS       Exact recorded tool status for calls/search
  --in all|input|output Search tool fields (default all); implies tool search
  --view VIEW           raw/input/output/search/input-text; message: raw/search
  --call-ids            Include call ID arrays in conversation (default counts)
  --full-input          Include complete inputs in calls (default previews)
  --type TYPE           Message-type filter; 'tool' searches tool parts
  --path TEXT           Literal path filter on original record/input
  --all                 List calls including those without a later reply
  --offset N            Zero-based list offset (default 0)
  --limit N             List page size (default 50; 0 = all)
  --start N             Raw JSON character offset for result/message
  --length N            Raw JSON characters to return (default 0 = all)
  --at ID               Context anchor: event, message or native call ID
  --before N            Context events before anchor (default 3)
  --after N             Context events after anchor (default 3)
  --failed              Calls with recorded tool error or nonzero exit
  --budget N            Maximum JSON output characters (default 16000; 0 = unlimited)
  --item-start N        Continue text inside first conversation item
  --item-hash HASH      Validate a conversation text continuation
  --matches N           Search matches per record (default 3; max 100)
  --match-offset N      Continue matches inside a selected record
  --expect-hash SHA256  Reject changed evidence when resuming a read
  --response-start N    Resume an explicitly marked JSON response fragment
  --response-hash HASH  Validate a response fragment continuation
  --cache auto|off      Reuse compact metadata catalogues (default auto)
  --cache-dir PATH      Dedicated cache directory; also SA_CACHE_DIR
  --cache-max-mb N      Disk limit in MiB (default 128)
  --cache-memory-mb N   In-process encoded catalogue limit (default 16; 0 disables)
  --cache-entry-mb N    Maximum decoded entry size in MiB (default 8)
  --cache-ttl-hours N   Idle expiry (default 168)
  --cache-max-entries N Maximum entry count (default 256)
  --profile            Print loading/cache/allocation diagnostics to stderr
  -h, --help            Show help

All data output is JSON. Calls use stable MESSAGE_ID@PART_INDEX identifiers.
Raw results are complete as stored, including errors and truncation metadata.
Resume command strings select original records; this CLI never executes them.
`

type options struct {
	MCP bool
	CacheSettings
	SourceSettings
	CacheCommand                                                          string
	Command, DB, Reply, Call, Message, Query, Tool, Type, Path            string
	User, Status, In, View                                                string
	At, ExpectHash, ResponseHash, ItemHash                                string
	Sessions                                                              []string
	All, Regex, CaseSensitive, Help                                       bool
	CallIDs, FullInput                                                    bool
	Failed                                                                bool
	Offset, Limit, Start, Length                                          int
	Before, After, Budget, ItemStart, Matches, MatchOffset, ResponseStart int
}

func defaultDB() string {
	if root := os.Getenv("XDG_DATA_HOME"); root != "" {
		return filepath.Join(root, "opencode", "opencode.db")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "opencode", "opencode.db")
}

func parse(args []string) (options, error) {
	o := options{CacheSettings: cacheDefaults(), SourceSettings: sourceDefaults(), DB: defaultDB(), Limit: 50, Before: 3, After: 3, Budget: 16000, Matches: 3}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(strings.TrimSpace(a), "opencode ") || strings.HasPrefix(strings.TrimSpace(a), "codex ") || strings.HasPrefix(strings.TrimSpace(a), "claude ") {
			fields := strings.Fields(a)
			id, ok := selectionCommand(fields)
			if !ok {
				return o, fmt.Errorf("expected a resume command, got %q", a)
			}
			o.Sessions = append(o.Sessions, id)
			continue
		}
		if a == "opencode" || a == "codex" || a == "claude" || a == "opencode.exe" || a == "codex.exe" || a == "claude.exe" {
			if i+2 >= len(args) {
				return o, fmt.Errorf("incomplete resume command")
			}
			id, ok := selectionCommand(args[i : i+3])
			if !ok {
				return o, fmt.Errorf("invalid resume command for %s", a)
			}
			o.Sessions = append(o.Sessions, id)
			i += 2
			continue
		}
		if a == "-h" || a == "--help" {
			o.Help = true
			continue
		}
		if a == "--all" {
			o.All = true
			continue
		}
		if a == "--failed" {
			o.Failed = true
			continue
		}
		if a == "--profile" {
			o.Profile = true
			continue
		}
		if a == "--call-ids" {
			o.CallIDs = true
			continue
		}
		if a == "--full-input" {
			o.FullInput = true
			continue
		}
		if a == "--regex" {
			o.Regex = true
			continue
		}
		if a == "--case-sensitive" {
			o.CaseSensitive = true
			continue
		}
		if !strings.HasPrefix(a, "-") {
			if o.Command == "cache" && o.CacheCommand == "" {
				o.CacheCommand = a
				continue
			}
			if id, e := history.NormalizeSelector(a); e == nil {
				o.Sessions = append(o.Sessions, id)
				continue
			}
			if o.Command != "" {
				return o, fmt.Errorf("unexpected argument %q", a)
			}
			o.Command = a
			continue
		}
		key, val, inline := strings.Cut(a, "=")
		if !inline {
			i++
			if i >= len(args) {
				return o, fmt.Errorf("missing value for %s", key)
			}
			val = args[i]
		}
		switch key {
		case "-s", "--session":
			o.Sessions = append(o.Sessions, strings.Split(val, ",")...)
		case "--db":
			o.DB = val
			o.DBExplicit = true
		case "--codex-home":
			o.CodexHome = val
		case "--claude-home":
			o.ClaudeHome = val
		case "--source":
			o.SourceFiles = append(o.SourceFiles, val)
		case "--manifest":
			o.Manifests = append(o.Manifests, val)
		case "--source-map":
			id, path, e := sourceMapArgument(val)
			if e != nil {
				return o, e
			}
			o.SourceMap[id] = path
		case "--out":
			o.Out = val
		case "--cache":
			o.CacheMode = val
		case "--cache-dir":
			o.CacheDir = val
		case "--reply":
			o.Reply = val
		case "--user":
			o.User = val
		case "--status":
			o.Status = val
		case "--in":
			o.In = val
		case "--view":
			o.View = val
		case "--at":
			o.At = val
		case "--expect-hash":
			o.ExpectHash = val
		case "--response-hash":
			o.ResponseHash = val
		case "--item-hash":
			o.ItemHash = val
		case "--call":
			o.Call = val
		case "--message":
			o.Message = val
		case "--query":
			o.Query = val
		case "--tool":
			o.Tool = val
		case "--type":
			o.Type = val
		case "--path":
			o.Path = val
		case "--offset", "--limit", "--start", "--length", "--before", "--after", "--budget", "--item-start", "--matches", "--match-offset", "--response-start", "--cache-max-mb", "--cache-memory-mb", "--cache-entry-mb", "--cache-ttl-hours", "--cache-max-entries":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return o, fmt.Errorf("%s requires a non-negative integer", key)
			}
			switch key {
			case "--offset":
				o.Offset = n
			case "--limit":
				o.Limit = n
			case "--start":
				o.Start = n
			case "--length":
				o.Length = n
			case "--before":
				o.Before = n
			case "--after":
				o.After = n
			case "--budget":
				o.Budget = n
			case "--item-start":
				o.ItemStart = n
			case "--matches":
				o.Matches = n
			case "--match-offset":
				o.MatchOffset = n
			case "--response-start":
				o.ResponseStart = n
			case "--cache-max-mb":
				o.CacheMaxMB = n
			case "--cache-memory-mb":
				o.CacheMemoryMB = n
			case "--cache-entry-mb":
				o.CacheEntryMB = n
			case "--cache-ttl-hours":
				o.CacheTTLHours = n
			case "--cache-max-entries":
				o.CacheMaxEntries = n
			}
		default:
			return o, fmt.Errorf("unknown option %s", key)
		}
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, id := range o.Sessions {
		var e error
		id, e = history.NormalizeSelector(id)
		if e != nil {
			return o, e
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	o.Sessions = ids
	if o.Out != "" && o.Command != "import" {
		return o, fmt.Errorf("--out applies to import")
	}
	if err := o.CacheSettings.validate(); err != nil {
		return o, err
	}
	if o.Command == "cache" && o.CacheCommand == "" {
		o.CacheCommand = "status"
	}
	if o.Command == "cache" && o.CacheCommand != "status" && o.CacheCommand != "prune" && o.CacheCommand != "clear" {
		return o, fmt.Errorf("cache expects status, prune or clear")
	}
	if o.In != "" && o.In != "all" && o.In != "input" && o.In != "output" {
		return o, fmt.Errorf("--in must be all, input or output")
	}
	if o.View != "" && o.View != "raw" && o.View != "input" && o.View != "output" && o.View != "search" && o.View != "input-text" {
		return o, fmt.Errorf("--view must be raw, input, output, search or input-text")
	}
	if o.In != "" && o.Command != "search" {
		return o, fmt.Errorf("--in applies to search")
	}
	if o.View != "" && o.Command != "result" && !(o.Command == "message" && (o.View == "raw" || o.View == "search")) {
		return o, fmt.Errorf("--view applies to result; message supports raw/search")
	}
	if (o.Reply != "" || o.User != "") && o.Command != "calls" && o.Command != "search" && o.Command != "overview" && o.Command != "files" {
		return o, fmt.Errorf("--reply and --user apply to calls/search/overview/files")
	}
	if (o.Status != "" || o.Failed) && o.Command != "calls" && o.Command != "search" {
		return o, fmt.Errorf("--status/--failed apply to calls/search")
	}
	if o.Reply != "" && o.User != "" {
		return o, fmt.Errorf("choose --reply or --user, not both")
	}
	if o.Command == "search" && toolSearch(o) && o.Type != "" && o.Type != "tool" {
		return o, fmt.Errorf("tool search requires --type tool or no --type")
	}
	if o.Budget != 0 && o.Budget < 2048 {
		return o, fmt.Errorf("--budget must be 0 or at least 2048 characters")
	}
	if o.Matches < 1 || o.Matches > 100 {
		return o, fmt.Errorf("--matches must be between 1 and 100")
	}
	if o.ItemStart > 0 && o.Command != "conversation" {
		return o, fmt.Errorf("--item-start applies to conversation")
	}
	if o.ItemHash != "" && o.Command != "conversation" {
		return o, fmt.Errorf("--item-hash applies to conversation")
	}
	if o.ResponseStart > 0 && o.ResponseHash == "" {
		return o, fmt.Errorf("--response-start requires --response-hash")
	}
	if o.At != "" && o.Command != "context" {
		return o, fmt.Errorf("--at applies to context")
	}
	if o.ExpectHash != "" && o.Command != "result" && o.Command != "message" {
		return o, fmt.Errorf("--expect-hash applies to result/message")
	}
	if o.MatchOffset > 0 && o.Command != "search" {
		return o, fmt.Errorf("--match-offset applies to search")
	}
	if o.MatchOffset > 0 && o.Call == "" && o.Message == "" {
		return o, fmt.Errorf("--match-offset requires --call or --message")
	}
	if o.Command == "search" && o.Call != "" && o.Message != "" {
		return o, fmt.Errorf("choose --call or --message for search")
	}
	return o, nil
}
