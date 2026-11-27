# Session Archaeologist

**From conversation to execution evidence.**

[中文](README.md) | English

Session Archaeologist is a local session-history tool for people and AI agents. It reads original **OpenCode, Codex, and Claude Code** records to retrieve commands, tool arguments, execution results, and decision context still retained in history before context compaction.

Start with the direct user–assistant conversation, inspect calls behind a selected reply, then read individual original results as needed. The CLI and stdio MCP server share one query engine, packaged as a standalone Go binary for Windows.

## Features

- **Multiple providers and sessions:** query several sessions together, including mixed providers.
- **Progressive inspection:** conversation → calls associated with a reply or user request → original inputs and results.
- **Search and navigation:** keywords, regular expressions, tool names, paths, status filters, and neighboring events.
- **Execution overviews:** per-request tool counts, recorded errors, exit codes, and structured file operations.
- **Source references:** session IDs, original messages, and SQLite or JSONL source locations.
- **Resumable large results:** character budgets, pagination, and hash-checked continuation reads.
- **MCP integration:** 14 tools with native follow-up tool actions.
- **Bounded caching:** compact metadata catalogues, on-demand body reads, capacity eviction, and expiry.

The tool preserves original history and requires no separate database, indexing service, or model API. Commands found in history are treated as evidence.

## Build

Requires **Go 1.25 or later**. The first build downloads dependencies.

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -o bin/sa.exe ./cmd/sa
```

After building, only `sa.exe` is needed at runtime. Go, Node, Python, and the original agent CLIs are not required.

## Quick start

Replace `SESSION_ID`, `UUID`, and paths with actual values. Pass familiar resume commands directly, or select sessions with `-s`:

```powershell
.\bin\sa.exe sessions "opencode -s ses_SESSION_ID" "codex resume UUID" "claude --resume UUID"
.\bin\sa.exe conversation "opencode -s ses_SESSION_ID" "codex resume UUID" "claude --resume UUID" --limit 20
.\bin\sa.exe conversation -s codex:UUID -s claude:UUID
```

Session order follows selection order, with duplicate selections removed. Each item retains its session identity; investigators establish cross-session relationships from evidence.

Copy a reply entry's `id`, or a user message ID, from the conversation to inspect calls:

```powershell
.\bin\sa.exe calls -s codex:UUID --reply REPLY_ID
.\bin\sa.exe calls -s codex:UUID --user USER_MESSAGE_ID
.\bin\sa.exe result -s codex:UUID --call CALL_ID --view output
.\bin\sa.exe result -s codex:UUID --call CALL_ID --view raw --budget 0
```

`--user` covers the entire request, including calls without a subsequent reply. Use `calls --all` for every call. Call lists show input previews by default. `result` defaults to original records; `--view input` or `output` focuses the read.

```powershell
.\bin\sa.exe search -s codex:UUID --in output --query 'error'
.\bin\sa.exe overview -s codex:UUID
.\bin\sa.exe context -s codex:UUID --at CALL_ID --before 3 --after 3
.\bin\sa.exe coverage -s codex:UUID
```

## Import and reuse multiple sessions

`import` resolves and validates sources, then saves a JSON manifest containing session IDs and source paths:

```powershell
.\bin\sa.exe import "opencode -s ses_SESSION_ID" "codex resume UUID" "claude --resume UUID" --out sessions.json
.\bin\sa.exe conversation --manifest sessions.json
.\bin\sa.exe search --manifest sessions.json --in output --query 'error'
```

You can also select native JSONL files directly:

```powershell
.\bin\sa.exe import --source 'D:\histories\codex.jsonl' --source 'D:\histories\claude.jsonl' --out sessions.json
```

Manifests store references; original history stays in place. Both `--manifest` and `--source` are repeatable.

## Connect through MCP

Add this configuration to a client supporting stdio MCP, replacing the binary path:

```json
{
  "mcpServers": {
    "session-archaeologist": {
      "command": "D:\\tools\\sa.exe",
      "args": ["mcp"]
    }
  }
}
```

To preselect sessions, use args `["mcp", "--manifest", "D:\\histories\\sessions.json"]`. Agents can also pass several complete resume commands or session selectors in the `sessions` array of tool arguments.

Recommended sequence: `sa_sessions` → `sa_conversation` → `sa_calls` → `sa_result`. Returned continuation actions contain `tool` and `arguments`, ready for the next call. Each call uses its explicit selection or the server's startup defaults.

See the [MCP guide, in Chinese](docs/MCP.md) and the [client configuration template](examples/mcp-config.json).

## Commands and tools

| CLI | MCP | Purpose |
| --- | --- | --- |
| `sessions` | `sa_sessions` | Session metadata, record counts, and unassigned calls |
| `conversation` | `sa_conversation` | Direct dialogue and compaction markers |
| `calls` | `sa_calls` | Calls scoped by reply, user request, or all calls |
| `result` | `sa_result` | Original tool call and linked results |
| `message` | `sa_message` | Original message record |
| `search` | `sa_search` | Search messages and tool inputs or outputs |
| `overview` | `sa_overview` | Recorded execution facts for each request |
| `context` | `sa_context` | Events surrounding an anchor |
| `coverage` | `sa_coverage` | Source boundaries, compaction, and related resources |
| `files` | `sa_files` | File operations from structured records |
| `import` | `sa_import` | Validate sources and return a manifest; CLI supports saving with `--out` |
| `cache status/prune/clear` | `sa_cache_status/prune/clear` | Inspect, prune, or clear the cache |

## Sources and coverage

| Provider | Default location | Override |
| --- | --- | --- |
| OpenCode | `%USERPROFILE%\.local\share\opencode\opencode.db`; honors `XDG_DATA_HOME` | `--db PATH` |
| Codex | `sessions` and `archived_sessions` under `CODEX_HOME` or `%USERPROFILE%\.codex` | `--codex-home PATH` |
| Claude Code | `projects` under `CLAUDE_CONFIG_DIR` or `%USERPROFILE%\.claude` | `--claude-home PATH` |

OpenCode currently supports the `session_v2`, `session_message`, and `session_part` formats. Codex and Claude Code use native JSONL files. Select files with `--source`, or override an already selected source path with `--source-map provider:UUID=PATH`.

Evidence is limited to what the original records retain. Existing truncation, missing records, and compaction boundaries are preserved or reported in coverage. Claude Code subagent sidecars are currently listed in coverage and await automatic expansion. File-operation extraction uses structured tool arguments; actual changes made by arbitrary shell scripts require inspecting their results.

## Output and cache

Data output is JSON with `schema_version: "0.2"`. Defaults are **16000 JSON characters** per response and **50 items** per list page. `--budget 0` requests unlimited output; `--limit 0` requests all items that fit the budget. Follow returned continuation actions for more content. Restart the read if evidence hashes change.

The cache stores compact metadata catalogues; complete tool bodies are read from their sources on demand. Defaults: **128 MiB** disk, **16 MiB** encoded in-memory catalogues, **8 MiB** decoded per entry, **256 entries**, and **7 days** of idle expiry. These are cache limits; parsing and query results also require temporary memory.

```powershell
.\bin\sa.exe cache status
.\bin\sa.exe cache prune
.\bin\sa.exe cache clear
.\bin\sa.exe conversation -s codex:UUID --cache off --profile
```

Cleanup operates only on cache files managed by this tool. A persistent MCP process reuses the bounded cache and serializes queries and cleanup to control peak memory.

## Documentation and validation

- [Source layout and development guide](docs/DEVELOPMENT.md)
- [CLI options, examples, and current limits — Chinese](docs/CLI.md)
- [MCP setup and calling conventions — Chinese](docs/MCP.md)
- [MCP client configuration template](examples/mcp-config.json)

```powershell
go test ./...
go vet ./...
```
