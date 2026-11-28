# Session Archaeologist

**Let your AI look up what it actually did.**

[中文](README.zh-CN.md) | English · [npm](https://www.npmjs.com/package/session-archaeologist)

How did we solve that problem last time? Which command worked? What failed? Where is the tool output from before context compaction?

**Session Archaeologist makes local histories from 18 coding agents queryable and traceable** — including OpenCode, Codex, Claude Code, Cursor, Copilot CLI, Gemini CLI, Grok Build, Kimi Code, Hermes, Pi and OpenClaw. See the [full support matrix](docs/PROVIDERS.md) for formats and evidence depth. Inspect them directly in your terminal, or connect through MCP so your working agent can consult earlier sessions as needed.

```text
User–assistant conversation  →  Calls behind a reply  →  Original inputs and results
     Understand the work          Locate the action          Check the evidence
```

Start with a few exchanges and drill down to the commands and results that matter. Long sessions can be read in manageable pieces.

## When would you use it?

- **Resume earlier work:** recover the investigation and implementation process after switching windows, changing agents, or going through context compaction.
- **Find a working approach:** locate earlier commands, configuration changes, and edits, then check their actual results.
- **Review failed attempts:** search errors and inspect surrounding events to understand what was tried and where it went wrong.
- **Connect work across sessions:** investigate several agents' histories together to support work summaries, handoffs, and later decisions with original records.

For example, after connecting MCP, ask your agent:

> Review this Codex session. Start with the user–assistant conversation, locate the final approach, and inspect earlier tool calls as needed. List key commands, failed attempts, and validation results, with source references.

The tool retrieves records; the agent interprets and summarizes them. The query tool itself needs no model API.

## Why use it?

| Feature | What you get |
| --- | --- |
| **Conversation first, details on demand** | Understand requirements and conclusions before pulling tool details into context. |
| **Original evidence** | Check actual arguments, outputs, errors, and exit codes to establish what happened. |
| **18 providers in one query** | Mix desktop Cursor records and coding CLI histories when work spans several agents. |
| **Built for agents** | 15 MCP tools with source locations and follow-up actions for continued investigation. |
| **Local reads, preserved history** | Read original databases or JSONL files without uploading history or deploying an extra service. |
| **On-demand loading and bounded caching** | Read complete bodies when needed; reclaim metadata caches through capacity limits, expiry, and manual cleanup. |
| **Ready to run after installation** | The npm package bundles six platform builds; no Go toolchain or original agent CLI is needed. |

## Install with one command

Requires **Node.js 20 or later**. Supports **Windows, Linux, and macOS on x64 / arm64**.

```sh
npm install -g session-archaeologist
sa --help
```

`sa` and `session-archaeologist` are two command names for the same tool. Native binaries are included in the package, with no separate binary download during installation.

**0.4.0 development build:** covers all 17 session-provider families in CC Switch, plus Cursor, and registers MCP for 17 clients. Some formats retain dialogue only; the [matrix](docs/PROVIDERS.md) states the exact evidence available. New adapters need the 0.4.0 build: `npm install -g ./dist/session-archaeologist-0.4.0.tgz`. A registry install uses the published version; check it with `sa --version`.

Installation makes the commands available. Register MCP explicitly for your client:

```sh
sa --version
sa doctor --check-mcp
sa mcp install --client codex
```

Use `--client` with any provider in the [MCP configuration matrix](docs/PROVIDERS.md#mcp-client-configuration), including `claude`, `cursor`, `copilot`, `kimi`, `hermes`, `pi` and `omp`. OpenClaw history is supported; it has no native MCP registration in the reference integration. Installation defaults to user scope; add `--scope project --project PATH` for a project (Copilot CLI uses user configuration). Use `--dry-run` to preview or `sa mcp uninstall --client codex` to remove the registration. Existing configuration is backed up before changes. Reload your client's MCP connection afterward.

See the [0.2.0 onboarding guide, in Chinese](docs/ONBOARDING.md) for paths, configuration formats and diagnostic behavior. Registry installation alone keeps client configuration unchanged.

New-provider examples:

```sh
sa discover --provider cursor --recent 20
sa discover --provider kimi --recent 20
sa discover --provider hermes --recent 20
sa conversation -s pi:SESSION_ID -s openclaw:OTHER_ID
sa conversation "copilot --resume SESSION_ID"
sa conversation "gemini --resume SESSION_ID"
sa conversation "grok --resume SESSION_ID"
sa mcp install --client cursor
```

The [provider matrix and format guide](docs/PROVIDERS.md) explains source paths, raw record references and supported formats. Copilot support covers the CLI. Gemini and Grok JSONL journals expose physical history with patch/rewind boundaries; Cursor TXT transcripts keep tool annotations as literal text.

## Try it: inspect an earlier session

If you do not remember the session ID, find it first:

```sh
sa sessions --recent 20
sa discover --provider codex --project PATH --recent 20
sa discover --query "regression"
```

Discovery returns recent sessions with project paths, short title previews and ready-to-use read actions. MCP exposes the same operation as `sa_discover`. Title search uses bounded previews; use `search` on selected sessions for full-record searches.

### 1. Give it your session's resume command

Quote the resume command you already have and pass it as a query argument:

```sh
sa conversation "codex resume UUID"
sa conversation "claude --resume UUID"
sa conversation "opencode -s ses_SESSION_ID"
```

Replace `UUID` and `ses_SESSION_ID` with actual session IDs. Resume commands identify the history to read; the tool reads the underlying records directly.

The first view contains direct user–assistant dialogue and compaction markers. Tool output is available for the next step. Results are JSON, suitable for scripts and agents.

### 2. Find a reply and inspect the calls behind it

Copy a reply entry's `id` from the conversation, then a call's `id` from the call list:

```sh
sa calls -s codex:UUID --reply REPLY_ID
sa result -s codex:UUID --call CALL_ID --view output
```

Follow a final answer back to the operations and tool results behind it. To inspect an entire user request, use `--user USER_MESSAGE_ID`; `--all` lists every call.

### 3. Search directly or start with an overview

```sh
sa search -s codex:UUID --in output --query "error"
sa overview -s codex:UUID
sa context -s codex:UUID --at CALL_ID --before 3 --after 3
```

`overview` shows recorded execution facts for each request. `context` reveals events around a selected call or message.

## Investigate several sessions together

Mix several providers in one query. These three resume commands select three histories:

```sh
sa conversation "opencode -s ses_SESSION_ID" "codex resume UUID" "claude --resume UUID"
```

Save a frequently used selection as a manifest:

```sh
sa import "codex resume UUID" "claude --resume UUID" --out sessions.json
sa conversation --manifest sessions.json
sa search --manifest sessions.json --in output --query "error"
```

Manifests store session and source-path references; original history stays in place. You can also select native Codex / Claude Code JSONL files with `--source PATH`.

## Let your agent investigate: MCP setup

After global npm installation, add a **stdio** service through your client's MCP configuration. These examples use the `mcpServers` JSON structure; configuration locations and formats depend on the client.

**Windows:**

```json
{
  "mcpServers": {
    "session-archaeologist": {
      "command": "cmd",
      "args": ["/c", "sa", "mcp"]
    }
  }
}
```

**Linux / macOS:**

```json
{
  "mcpServers": {
    "session-archaeologist": {
      "command": "sa",
      "args": ["mcp"]
    }
  }
}
```

The client process must have Node and global npm commands on its PATH. For a standalone binary, configure its absolute path directly with args `["mcp"]`.

Reload the client's MCP connection, then ask the agent to call `sa_sessions` or `sa_conversation` with the sessions to investigate. For example, arguments to `sa_conversation`:

```json
{
  "sessions": ["codex resume UUID", "claude --resume UUID"],
  "limit": 20
}
```

The agent can follow `sa_conversation` → `sa_calls` → `sa_result`, or use search, surrounding events, and coverage reports. Results include follow-up `tool` and `arguments` values for continued reads.

To preselect an investigation scope, start with `mcp --manifest PATH`. See the [MCP guide, in Chinese](docs/MCP.md), plus configuration examples for [Windows npm](examples/mcp-config.npm.windows.json), [Linux/macOS npm](examples/mcp-config.npm.json), and a [standalone binary](examples/mcp-config.json).

## Long records, original content, and caching

Default responses contain up to **16000 JSON characters**, with up to **50 items** per list page. Follow returned actions for more content; continuation hashes detect changes to the evidence. When you need a complete response in one read:

```sh
sa result -s codex:UUID --call CALL_ID --view raw --budget 0
```

Complete reads are limited to what the original history retained. Existing truncation, missing records, and compaction boundaries are preserved or described in `coverage`. Claude Code subagent sidecars are currently listed in coverage and await automatic expansion.

The cache stores compact metadata catalogues. Defaults are **128 MiB** of disk cache, **16 MiB** of encoded in-memory catalogues, **256 entries**, and **7 days** of idle expiry. Parsing and query results require additional temporary memory.

```sh
sa cache status
sa cache prune
sa cache clear
```

Cleanup affects only cache files managed by this tool. Use `--cache off` to disable query caching and `--profile` for loading diagnostics.

## Find the command you need

| I want to… | CLI command | MCP tool |
| --- | --- | --- |
| Find sessions without knowing their IDs | `discover` | `sa_discover` |
| Confirm which sessions are selected | `sessions` | `sa_sessions` |
| Read the user–assistant conversation | `conversation` | `sa_conversation` |
| Inspect actions behind a reply | `calls` | `sa_calls` |
| Check an original tool result | `result` | `sa_result` |
| Read an original message | `message` | `sa_message` |
| Search commands, errors, or outputs | `search` | `sa_search` |
| Get an overview of a request | `overview` | `sa_overview` |
| See events around an anchor | `context` | `sa_context` |
| Check coverage and missing sources | `coverage` | `sa_coverage` |
| Inspect structured file operations | `files` | `sa_files` |
| Reuse a selection of sessions | `import` | `sa_import` |
| Inspect or clean the cache | `cache status/prune/clear` | `sa_cache_status/prune/clear` |

## Documentation and development

- [Provider matrix, storage formats and new-client setup](docs/PROVIDERS.md)
- [0.2.0 onboarding, MCP registration and diagnostics — Chinese](docs/ONBOARDING.md)
- [Full CLI options, source locations, and compatibility — Chinese](docs/CLI.md)
- [MCP setup and calling conventions — Chinese](docs/MCP.md)
- [Source layout, builds, and development](docs/DEVELOPMENT.md)

Source builds require **Go 1.25+**. For example, in Windows PowerShell:

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -o bin/sa.exe ./cmd/sa
go test ./...
go vet ./...
```

Standalone binaries run without Node. Maintainers can build and validate the npm package with `npm run build`, `npm test`, and `npm pack --pack-destination dist`.
