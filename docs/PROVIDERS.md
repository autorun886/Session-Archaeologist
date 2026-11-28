# 0.3.0 provider support

Session Archaeologist now reads seven local history sources through the same
conversation → calls → original results workflow. Existing OpenCode, Codex and
Claude Code behavior is retained. The additional adapters are independent Go
implementations informed by upstream formats and CC Switch's public readers.

## Support matrix

| Provider | History source | Discovery and dialogue | Structured calls/results | MCP registration |
| --- | --- | --- | --- | --- |
| OpenCode | Existing SQLite schema | Yes | Yes | User/project |
| Codex | Native rollout JSONL | Yes | Yes | User/project |
| Claude Code | Native session JSONL | Yes | Yes | User/project |
| Cursor desktop | `User/globalStorage/state.vscdb`, `cursorDiskKV` Composer/bubble records | Yes | `toolFormerData` arguments, result and error | User/project |
| Cursor transcript | `.cursor/projects/*/agent-transcripts/**` JSONL or role-delimited TXT | Yes | TXT stays literal; no inferred tool execution | User/project |
| GitHub Copilot CLI | `session-state/<id>/events.jsonl` | Yes | Requests/start deduplication; completion results/errors | User |
| Gemini CLI | `tmp/*/chats/session-*.json` and `.jsonl` | Yes | `toolCalls`, results, display results and journal result patches | User/project |
| Grok Build CLI | `sessions/**/<id>/updates.jsonl` plus `summary.json` | Yes | ACP calls/updates; recorded raw inputs/outputs | User/project |

Copilot here means **GitHub Copilot CLI**, not VS Code chat, Copilot Studio or
Microsoft 365 Copilot. Gemini means **Gemini CLI**, not browser conversations or
the Code Assist extension. Cursor's opaque CLI `store.db`/`agentKv` formats and
legacy `ItemTable` chat formats are outside this adapter; supported exported
transcripts can be selected explicitly instead.

## Quick start

```sh
sa discover --provider cursor --recent 20
sa discover --provider copilot --recent 20
sa discover --provider gemini --recent 20
sa discover --provider grok --recent 20

sa conversation -s cursor:SESSION_ID
sa conversation "copilot --resume SESSION_ID"
sa conversation "gemini --resume SESSION_ID"
sa conversation "grok --resume SESSION_ID"
```

Replace SESSION_ID with an actual ID from discovery. Qualified selectors accept
provider-native IDs; `grokbuild:ID` and `grok-build:ID` normalize to `grok:ID`.
Bare UUID lookup retains its existing Codex/Claude scope, so qualify new providers.
Resume text identifies a source and is never executed.

```sh
sa import "gemini --resume GEMINI_ID" "copilot --resume COPILOT_ID" "grok --resume GROK_ID" -s cursor:CURSOR_ID --out sessions.json
sa conversation --manifest sessions.json
sa calls --manifest sessions.json --user USER_MESSAGE_ID
sa result --manifest sessions.json --call CALL_ID --view output
sa search --manifest sessions.json --in output --query "error"
```

Each source uses the same JSON output, budgets, paging, evidence hashes,
`overview`, `files`, `context`, and `coverage` tools. MCP tool count remains 15;
provider and root parameters expand the existing tools.

## Source roots

| Flag | Default |
| --- | --- |
| `--cursor-home` | Windows `%APPDATA%/Cursor/User`; macOS `~/Library/Application Support/Cursor/User`; Linux `$XDG_CONFIG_HOME/Cursor/User` or `~/.config/Cursor/User` |
| `--copilot-home` | `COPILOT_HOME`, otherwise `~/.copilot` |
| `--gemini-home` | `$GEMINI_CLI_HOME/.gemini`, otherwise `~/.gemini` |
| `--grok-home` | `GROK_HOME`, otherwise `~/.grok` |

Explicit flags point to the actual data directory. In particular,
`GEMINI_CLI_HOME` replaces Gemini's **parent home**, while `--gemini-home` points
directly to `.gemini`. A Cursor override can also point directly to a `state.vscdb`
file. Default Cursor discovery additionally checks `~/.cursor/projects` for
exported transcripts; custom roots keep discovery within that supplied root.

MCP equivalents are `cursor_home`, `copilot_home`, `gemini_home`, and `grok_home`.

Use `--source` for individual JSON/JSONL transcripts, Grok `summary.json` or logs.
A Cursor database holds multiple conversations, so supply its session ID too:

```sh
sa conversation -s cursor:SESSION_ID --source-map "cursor:SESSION_ID=D:/histories/state.vscdb"
sa conversation --source "D:/histories/session-gemini.json"
sa conversation --source "D:/histories/events.jsonl"
```

Discovery actions and saved manifests preserve the resolved file path. Duplicate
sources for one provider/ID are reported as ambiguous; select an explicit mapping.

## What the adapters preserve

- **Cursor:** a SQLite read transaction pins metadata and bubble reads together,
  including when Cursor writes through WAL. Source references include database,
  table and exact record key. Missing referenced bubbles and child composers appear
  in coverage. Transcript-only sources describe their reduced coverage.
- **Copilot:** `assistant.message.toolRequests` and `tool.execution_start` refer to
  the same call ID and produce one call. Completion records preserve both results
  and errors; `detailedContent` is preferred in focused output when present.
  Subagent messages stay available as original records but are excluded from the
  parent dialogue and call attribution. Workspace YAML supplies optional metadata.
- **Gemini:** JSON messages are read by byte range without loading the whole
  document into memory. When a migrated `.jsonl` sibling exists, discovery prefers
  it over the old `.json`. JSONL is a **physical journal view**: patches and rewind
  directives remain traceable, earlier revisions remain visible, and result
  patches link by recorded tool ID. This is not an active-branch replay. Display
  results are preferred when present; raw records retain the model-facing fields.
- **Grok:** `updates.jsonl` is preferred because it is the persisted conversation
  stream. Adjacent text chunks are joined for readability with all fragment source
  references retained. `chat_history.jsonl` is a fallback for older/incomplete
  sources, marked in coverage because model-facing history may have been compacted.
  Rewind and compaction directives are recorded rather than silently discarded.

Raw tool evidence uses `linked_original_records`, retaining complete call and
result records with their source locations. SQLite values and JSON message records
remain original JSON values. Plain-text transcript message reads return the exact
selected body as a JSON string. Recorded exit/truncation fields are surfaced when
present; missing information stays unknown.

Only compact catalogues are cached. Full tool output remains in the source.
No provider CLI is launched to read history and no history file is rewritten.

## MCP registration

```sh
sa mcp install --client cursor --dry-run
sa mcp install --client cursor
sa mcp install --client copilot
sa mcp install --client gemini
sa mcp install --client grok
sa doctor --check-mcp
```

| Client | User configuration | Project configuration |
| --- | --- | --- |
| Cursor | `~/.cursor/mcp.json` | `.cursor/mcp.json` |
| Copilot CLI | `COPILOT_HOME/mcp-config.json` | No implicit file; an explicit `--config` can be passed to Copilot via `--additional-mcp-config` |
| Gemini CLI | `.gemini/settings.json` under its effective home | `.gemini/settings.json` |
| Grok Build | `GROK_HOME/config.toml` | `.grok/config.toml` |

Dry-run, backups, idempotency, removal and preservation of unrelated settings work
as in 0.2.0. Copilot uses `type:local` and defaults to `tools:["*"]`; existing tool
filters remain intact. Grok uses the TOML `mcp_servers` table. Clients still apply
their own trust, reload and approval rules.

## Format references

The implementation was written for this Go project; these sources informed format
verification. CC Switch's code is MIT licensed; no provider source files are bundled
into the npm package.

- [CC Switch session readers](https://github.com/farion1231/cc-switch/tree/main/src-tauri/src/session_manager/providers)
- [Gemini recording types](https://github.com/google-gemini/gemini-cli/blob/main/packages/core/src/services/chatRecordingTypes.ts)
- [Gemini recording/replay implementation](https://github.com/google-gemini/gemini-cli/blob/main/packages/core/src/services/chatRecordingService.ts)
- [Copilot event reference](https://docs.github.com/en/copilot/how-tos/copilot-sdk/features/streaming-events)
- [Grok session storage and persistence](https://github.com/xai-org/grok-build/tree/main/crates/codegen/xai-grok-shell/src/session/storage)
- [Cursor MCP configuration](https://prod.cursor.com/help/customization/mcp)
- [Copilot MCP configuration](https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-mcp-servers)
- [Gemini MCP configuration](https://geminicli.com/docs/tools/mcp-server/)
- [Grok MCP configuration](https://docs.x.ai/build/features/mcp-servers)
