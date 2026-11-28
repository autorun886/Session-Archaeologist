# Provider support — 0.4.0 development build

Session Archaeologist covers 18 local history-provider families through the same
conversation → calls → original results workflow: CC Switch's 17 plus Cursor.
Evidence depth depends on the native format, as detailed below. Existing OpenCode, Codex and
Claude Code behavior is retained. The additional adapters are independent Go
implementations informed by upstream formats and CC Switch's public readers.

New adapters require a 0.4.0 build; check `sa --version`. Before publication, use
`npm install -g ./dist/session-archaeologist-0.4.0.tgz`.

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
| Antigravity (`agy`) | Exported `brain/*/.system_generated/logs/transcript_full.jsonl`; summary SQLite fallback | Yes; index-only sessions expose metadata | Exported tools/results; binary-only trajectories have a coverage boundary | User |
| CodeBuddy (`codebuddy`) | `projects/**/*.jsonl` | Yes | Function calls and results | User |
| DeepSeek Harness (`dsh`) | `sessions/*/*/session.vN.jsonl[.zstd]` | Yes; highest generation | Message/tool records; streaming multi-frame Zstandard | User profiles |
| Hermes (`hermes`) | `state.db` sessions/messages; session JSONL/line-based JSON | Yes | OpenAI-style tools; original rows and encoded content | User |
| Kimi Code (`kimi`) | `sessions/*/*/agents/main/wire.jsonl`, state metadata | Committed human messages; legacy context fallback | Calls and tool results | User |
| MiniMax Code (`mcode`) | `v2/sqlite/runtime-state.sqlite` | Display messages | Display store has no execution trace; no inferred calls | User |
| Oh My Pi (`omp`) | Session JSONL | Yes; physical history | Pi-style tools/results | User |
| OpenClaw (`openclaw`) | `agents/*/sessions/*.jsonl` | Yes | Pi-style tools/results | No native registration in reference integration |
| Pi (`pi`) | Session JSONL | Yes; physical history | Tools/results and user shell executions | User |
| WorkBuddy (`workbuddy`) | `projects/**/*.jsonl` | Yes | Function calls and results | User |
| ZCode (`zcode`) | `cli/db/db.sqlite` session/message/part tables | Yes | Original tool-part inputs/results/errors | User |

All providers accept `-s PROVIDER:ID`. New examples:

```sh
sa discover --provider kimi --recent 20
sa discover --provider hermes --project "D:/work/project"
sa conversation -s kimi:SESSION_ID -s pi:OTHER_SESSION_ID
sa conversation "kimi --session SESSION_ID" "mcode --session OTHER_ID"
sa conversation "agy --conversation=SESSION_ID"
sa conversation pi --session "D:/exports/session.jsonl"
```

Aliases include `antigravity` → `agy`, `minimax`/`minimax-code` → `mcode`,
and `oh-my-pi` → `omp`. Use discovery's returned actions to avoid guessing IDs.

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

`--provider-home PROVIDER=PATH` is repeatable. MCP uses `provider_home`, a string
array such as `["kimi=D:/history/kimi","pi=D:/history/pi/agent"]`. Existing home
flags remain supported; OpenCode uses `--db`.

| Added provider | Native home / environment override |
| --- | --- |
| Antigravity | `~/.gemini`; CLI/IDE/ACP exports, CC Switch key profiles and T3 Code ACP instances |
| CodeBuddy | `CODEBUDDY_CONFIG_DIR`, otherwise `~/.codebuddy` |
| DeepSeek Harness | `DSH_HOME`, otherwise `~/.dsh` |
| Hermes | `HERMES_HOME`; Windows `%LOCALAPPDATA%/hermes`, elsewhere `~/.hermes` |
| Kimi Code | `KIMI_CODE_HOME`, otherwise `~/.kimi-code` |
| MiniMax Code | `MINIMAX_DATA_DIR`, then `MAVIS_DATA_DIR`, otherwise `~/.minimax` |
| Oh My Pi | `~/.omp/agent`; native agent directory and `OMP_PROFILE`/`PI_PROFILE` |
| OpenClaw | `OPENCLAW_STATE_DIR`, otherwise `~/.openclaw` |
| Pi | `PI_CODING_AGENT_DIR`, otherwise `~/.pi/agent` |
| WorkBuddy | `WORKBUDDY_CONFIG_DIR`, otherwise `~/.workbuddy` |
| ZCode | `~/.zcode` |

Pi/Oh My Pi honor `PI_CODING_AGENT_SESSION_DIR`; Pi also reads settings `sessionDir`.
Relative session directories need project context and are reported as non-enumerable.
Use an absolute home or an explicit file. Oh My Pi checks an existing
`$XDG_DATA_HOME/omp` data directory where applicable. Explicit homes override
automatic roots.

`--source PROVIDER=PATH` supplies the dialect for overlapping or renamed exports:

```sh
sa discover --provider kimi --provider-home "kimi=D:/history/kimi"
sa conversation --source "pi=D:/exports/renamed.jsonl"
sa conversation -s zcode:SESSION_ID --source-map "zcode:SESSION_ID=D:/archive/db.sqlite"
```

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

- **Pi/Oh My Pi/Kimi/Hermes:** original physical history is retained, including
  branches, rewinds and compaction records. This is not an active-branch replay;
  coverage states the boundary. Kimi prefers committed human messages when present;
  model-context duplicates remain accessible as original records.
- **Antigravity:** latest exported revision per step drives dialogue/tools;
  superseded revisions remain original messages/events. Results without call IDs
  pair in provider pending-call order and disclose the association. An index
  without an exported transcript exposes metadata only; binary trajectories are
  not decoded.
- **MiniMax:** migrated display rows take precedence over legacy display blobs.
  These contain dialogue rather than an execution trace; tool calls are not inferred.
- **DeepSeek Harness:** highest numeric generation wins. Zstandard frames stream
  with 128 MiB decoding limits and incomplete-tail reporting. Source offsets refer
  to the decoded stream and carry `encoding: "zstd"`. Sequential reads reuse a
  decoder; no decompressed history cache is written.
- **New SQLite adapters:** read transactions pin rows across a query, including
  WAL changes. Hermes raw evidence serializes original column values, including
  JSON stored as strings. MiniMax/ZCode retain original JSON column values.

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

## MCP client configuration

There are 17 registration clients. New user configuration paths below are relative
to the corresponding native home. `--config` can select an explicit file; implicit
project scope is limited to the original supported clients.

| Added client | Configuration and native shape |
| --- | --- |
| Antigravity | `config/mcp_config.json`, `mcpServers`, `disabled: false` |
| CodeBuddy | Existing `.mcp.json`, then `mcp.json`, then `~/.codebuddy.json`; default `.mcp.json` |
| DeepSeek Harness | `profiles/{web,desktop,headless,acp}/cordis.patch.yml`, MCP plugin patches |
| Hermes | `config.yaml`, `mcp_servers` |
| Kimi Code / MiniMax Code | `mcp.json`, native stdio entry |
| Oh My Pi | Agent `mcp.json`, native enabled state/denylist handling |
| Pi | Agent `mcp.json`, `mcpServers` |
| WorkBuddy | `mcp.json`, stdio entry |
| ZCode | `cli/config.json`, `mcpServers`, `enabled: true` |

DSH validates all target files before writing: web/desktop are prepared;
headless/acp profiles are updated when initialized. `--config` targets one file.
YAML edits retain comments/custom tags; duplicate managed entries are reported.
Oh My Pi registration removes this server from override lists while retaining
other entries and per-server options. OpenClaw history is supported; the reference
integration has no native MCP configuration.

```sh
sa mcp install --client kimi --dry-run
sa mcp install --client kimi
sa mcp install --client hermes
sa mcp install --client dsh --provider-home "dsh=D:/data/dsh"
```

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

New adapters were checked against CC Switch commit
[`2212741`](https://github.com/farion1231/cc-switch/tree/2212741fc430b21f79838b31b2ce330de71de9c0/src-tauri/src/session_manager/providers)
and its MCP modules. Tests cover every added family, long UTF-8 evidence,
cold/warm caches, compressed multi-frame logs, SQLite formats, mixed imports,
continuations and registration lifecycles. Original providers and Cursor also have
local real-history smoke tests. New fixtures follow reference schemas; this does
not imply live testing of every application/version.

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
