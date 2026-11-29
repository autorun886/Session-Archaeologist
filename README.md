# Session Archaeologist

**Let your agent pick up where you left off — without loading the whole history.**

[中文](README.zh-CN.md) | English · [npm](https://www.npmjs.com/package/session-archaeologist)

What did we change last time? Why did we choose this approach? Can another agent continue the work after a context reset?

**Session Archaeologist lets agents look up earlier work, one useful piece at a time.** Connect it through MCP or use the CLI to browse local histories from 18 coding agents, including OpenCode, Codex, Claude Code, Cursor, Copilot CLI, Gemini CLI, Grok Build, Kimi Code, Hermes, Pi and OpenClaw. See the [full support matrix](docs/PROVIDERS.md) for supported formats and available history.

```text
Find relevant sessions → Read the conversation → Open selected calls → Read needed results
```

Start with the conversation to understand the work, then open individual edits, commands or outputs when needed. This keeps unrelated history and large tool responses out of the agent's active context, leaving more room for the current task.

## When would you use it?

- **Continue a task:** find previous decisions and unfinished work after switching windows, changing agents, or going through context compaction.
- **Explain a change:** revisit the discussion, edits and tests behind a feature or configuration change.
- **Reuse an approach:** find commands and solutions that worked before, including the attempts that led to them.
- **Connect work across sessions:** bring together related work from several agents for a summary, handoff or next step.

## Example: “What changed in this widget's cache?”

You are working in `/work/dashboard` and ask your agent:

> What did you change in this widget's cache logic last time, and why?

With MCP connected, the agent can follow this path:

```text
You ask about the cache change
  → Agent uses sa_discover to find sessions for /work/dashboard
  → sa_conversation returns the user–assistant exchanges
  → Agent locates the discussion about the widget's cache
  → sa_calls opens the calls for that request or reply
  → sa_result returns selected edits or test output, if more detail is needed
  → Agent explains the changes, the reasoning and any relevant test results
```

The first read gives the agent the discussion and conclusions. If that answers the question, it can stop there. If you ask how expiration was changed or which tests ran, it can open just that part of the session. The rest of the history stays outside the current context.

The same pattern works for a design decision, a build fix, a deployment command or a handoff to another agent. Session Archaeologist retrieves the history; your agent decides what to read and how to use it. The tool itself needs no model API.

## Why use it?

| Feature | What you get |
| --- | --- |
| **Less history in active context** | Read the relevant conversation first; open individual calls and outputs only when needed. |
| **Details when you need them** | Move from a discussion to the edits, commands, arguments and results behind it. |
| **18 providers in one query** | Connect work spread across different agents and sessions. |
| **Built for agents** | 15 MCP tools with ready-to-use follow-up actions, pagination and adjustable response budgets. |
| **Local reads, preserved history** | Read local databases or JSONL files without uploading history or deploying an extra service. |
| **On-demand loading and bounded caching** | Read complete bodies when needed; reclaim metadata caches through capacity limits, expiry, and manual cleanup. |
| **Ready to run after installation** | The npm package bundles six platform builds; no Go toolchain or original agent CLI is needed. |

## Install with one command

Requires **Node.js 20 or later**. Supports **Windows, Linux, and macOS on x64 / arm64**.

```sh
npm install -g session-archaeologist
sa --help
```

`sa` and `session-archaeologist` are two command names for the same tool. Native binaries are included in the package, with no separate binary download during installation.

Installation makes the commands available. Register MCP explicitly for your client:

```sh
sa --version
sa doctor --check-mcp
sa mcp install --client codex
```

Choose your client with `--client`, for example `codex`, `claude`, `cursor`, `copilot`, `kimi`, `hermes` or `pi`. Registration uses user scope by default and backs up existing configuration. Reload your client's MCP connection afterward.

Use `--dry-run` to preview changes or `sa mcp uninstall --client codex` to remove the registration. See the [client configuration matrix](docs/PROVIDERS.md#mcp-client-configuration) for supported clients and scopes, and the [setup guide, in Chinese](docs/ONBOARDING.md) for configuration paths and diagnostics.

Installation alone makes the CLI available; run `sa mcp install` when you want an agent to use it through MCP. The [provider guide](docs/PROVIDERS.md) lists supported history formats and source locations.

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

## Read several sessions together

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

## Let your agent look things up: MCP setup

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

Reload the client's MCP connection, then ask the agent to call `sa_discover` to find relevant sessions, or `sa_conversation` with sessions you already know. For example, arguments to `sa_conversation`:

```json
{
  "sessions": ["codex resume UUID", "claude --resume UUID"],
  "limit": 20
}
```

The agent can follow `sa_conversation` → `sa_calls` → `sa_result`, or use search, surrounding events, and coverage reports. Results include follow-up `tool` and `arguments` values for continued reads.

To preselect a group of sessions, start with `mcp --manifest PATH`. See the [MCP guide, in Chinese](docs/MCP.md), plus configuration examples for [Windows npm](examples/mcp-config.npm.windows.json), [Linux/macOS npm](examples/mcp-config.npm.json), and a [standalone binary](examples/mcp-config.json).

## Long records, original content, and caching

Default responses contain up to **16000 JSON characters**, with up to **50 items** per list page. Follow returned actions for more content; continuation hashes detect changes to the source content. When you need a complete response in one read:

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
| Read a tool result | `result` | `sa_result` |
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
- [Installation, MCP registration and diagnostics — Chinese](docs/ONBOARDING.md)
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
