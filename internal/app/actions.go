package app

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
)

// Action describes a continuation for the selected CLI or MCP transport.
type Action struct {
	Command   string         `json:"command,omitempty"`
	Args      []string       `json:"args,omitempty"`
	Reason    string         `json:"reason,omitempty"`
	Tool      string         `json:"tool,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
}

func action(o options, reason string) Action {
	args := cliArguments(o)
	if o.MCP {
		return Action{Tool: "sa_" + o.Command, Arguments: mcpArguments(args[1:]), Reason: reason}
	}
	exe, err := os.Executable()
	if err != nil {
		exe = "sa"
	}
	return Action{Command: exe, Args: args, Reason: reason}
}

// cliArguments encodes a query without invoking a shell or constructing an action.
func cliArguments(o options) []string {
	if o.CacheMode == "" {
		o.CacheSettings = cacheDefaults()
	}
	db, _ := filepath.Abs(o.DB)
	a := []string{o.Command, "--db", db}
	if o.Directory {
		a = append(a, "--directory")
	}
	keys := make([]string, 0, len(o.ProviderHomes))
	for p := range o.ProviderHomes {
		keys = append(keys, p)
	}
	sort.Strings(keys)
	for _, p := range keys {
		a = append(a, "--provider-home", p+"="+o.ProviderHomes[p])
	}
	defaults := sourceDefaults()
	for _, kv := range [][3]string{{"--cursor-home", o.CursorHome, defaults.CursorHome}, {"--copilot-home", o.CopilotHome, defaults.CopilotHome}, {"--gemini-home", o.GeminiHome, defaults.GeminiHome}, {"--grok-home", o.GrokHome, defaults.GrokHome}} {
		if kv[1] != "" && kv[1] != kv[2] {
			a = append(a, kv[0], kv[1])
		}
	}
	if o.Command == "discover" || o.Command == "sessions" {
		for _, kv := range [][2]string{{"--provider", o.Provider}, {"--project", o.Project}} {
			if kv[1] != "" {
				a = append(a, kv[0], kv[1])
			}
		}
		if o.Recent > 0 {
			a = append(a, "--recent", strconv.Itoa(o.Recent))
		}
	}
	if o.Command == "cache" && o.CacheCommand != "" {
		a = append(a, o.CacheCommand)
	}
	if o.CacheMode == "off" {
		a = append(a, "--cache", "off")
	}
	if o.CacheDir != "" {
		dir, _ := filepath.Abs(o.CacheDir)
		a = append(a, "--cache-dir", dir)
	}
	for _, v := range []struct {
		flag   string
		n, def int
	}{{"--cache-max-mb", o.CacheMaxMB, 128}, {"--cache-memory-mb", o.CacheMemoryMB, 16}, {"--cache-entry-mb", o.CacheEntryMB, 8}, {"--cache-ttl-hours", o.CacheTTLHours, 168}, {"--cache-max-entries", o.CacheMaxEntries, 256}} {
		if v.n != v.def && (v.n != 0 || v.flag == "--cache-memory-mb" && o.CacheMode != "") {
			a = append(a, v.flag, strconv.Itoa(v.n))
		}
	}
	if o.Profile {
		a = append(a, "--profile")
	}
	for _, id := range o.Sessions {
		a = append(a, "-s", id)
		if file := o.SourceMap[id]; file != "" {
			a = append(a, "--source-map", id+"="+file)
		}
	}
	for _, kv := range [][2]string{{"--reply", o.Reply}, {"--user", o.User}, {"--call", o.Call}, {"--message", o.Message}, {"--query", o.Query}, {"--tool", o.Tool}, {"--type", o.Type}, {"--path", o.Path}, {"--status", o.Status}, {"--in", o.In}, {"--view", o.View}, {"--at", o.At}, {"--expect-hash", o.ExpectHash}, {"--response-hash", o.ResponseHash}, {"--item-hash", o.ItemHash}} {
		if kv[1] != "" {
			a = append(a, kv[0], kv[1])
		}
	}
	for _, flag := range []struct {
		name string
		on   bool
	}{{"--all", o.All}, {"--regex", o.Regex}, {"--case-sensitive", o.CaseSensitive}, {"--call-ids", o.CallIDs}, {"--full-input", o.FullInput}, {"--failed", o.Failed}} {
		if flag.on {
			a = append(a, flag.name)
		}
	}
	a = append(a, "--budget", strconv.Itoa(o.Budget), "--limit", strconv.Itoa(o.Limit))
	for _, kv := range []struct {
		key string
		n   int
	}{{"--offset", o.Offset}, {"--start", o.Start}, {"--length", o.Length}, {"--item-start", o.ItemStart}, {"--match-offset", o.MatchOffset}, {"--response-start", o.ResponseStart}} {
		if kv.n > 0 {
			a = append(a, kv.key, strconv.Itoa(kv.n))
		}
	}
	if o.Command == "context" {
		a = append(a, "--before", strconv.Itoa(o.Before), "--after", strconv.Itoa(o.After))
	}
	if o.Command == "search" {
		n := o.Matches
		if n == 0 {
			n = 3
		}
		a = append(a, "--matches", strconv.Itoa(n))
	}
	return a
}

func readAction(o options, sid, id, view string, start int, hash string, call bool) Action {
	n := options{Command: "message", DB: o.DB, Sessions: []string{sid}, View: view, Start: start, Length: 4000, ExpectHash: hash, Budget: o.Budget, Limit: 50}
	if call {
		n.Command = "result"
		n.Call = id
	} else {
		n.Message = id
	}
	return action(withCache(o, n), "read matching evidence")
}
