# Development layout

```text
cmd/sa/                  Executable entry, process signals, exit diagnostics
internal/app/            CLI and MCP adapters, shared query execution
  app.go                 Public application entry
  cli_options.go         CLI parsing and option validation
  discover.go            Session discovery responses and follow-up actions
  doctor.go              Read-only diagnostics and optional stdio self-test
  mcp_config.go          Client configuration registration, backup and removal
  version.go             Build version, independent from response schema
  cli_sources.go         Source selection, manifest import and saving
  cli_cache.go           Cache configuration, management and profiling
  query.go               Request execution and source snapshot lifetime
  search.go              Search and match navigation
  evidence.go            Pagination, original evidence and decoded text
  inspect.go             Call previews and focused output views
  actions.go             CLI/MCP follow-up actions
  response.go            Response budgets and continuation shaping
  mcp.go                 MCP registration, handlers and request scheduling
  mcp_options.go         MCP schemas and parameter adaptation
  errors.go              Shared structured error representation
internal/history/        Provider readers, source references and relationships
  native_reader.go       Shared lazy original-record reader for additional providers
  native_decode.go       Copilot/Gemini/Grok/Cursor normalization into existing models
  providers.go           Provider roots, discovery and native source detection
  cursor.go              Read-only Composer/bubble SQLite snapshots and transcripts
internal/cache/          Bounded metadata cache and platform-specific locking
docs/                    Usage and development documentation
examples/                Client configuration examples
npm/                     Node launcher, cross-platform package build and tests
  prebuilds/             Generated native binaries, excluded from Git
```

Tests live next to the implementation they exercise. The root directory holds
module configuration and the bilingual README files. Build output in `bin/` and
local validation artifacts in `.build/` are ignored by Git.

The npm package has no runtime npm dependencies. Its prepack hook cross-compiles
six binaries; installation uses the bundled binary without an install-time
download. Node inherits the native process streams and forwards arguments and
signals, keeping MCP stdout free of wrapper output. A local-only install hook sets
Unix executable permissions when an archive was produced on Windows. The launcher
also repairs permissions when install scripts were skipped and the file is writable.

```powershell
npm run build
npm test
npm pack --pack-destination dist
```

## Build and verify

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -o bin/sa.exe ./cmd/sa
go test ./...
go vet ./...
```

`cmd/sa` imports only the application's public entry and diagnostic formatter.
CLI and MCP both execute validated options through `execute`. An MCP process
passes its shared cache manager explicitly; context carries cancellation and
deadlines. Each query opens and closes its own source snapshot before returning
output to a potentially slow consumer.

Provider-specific parsing belongs in `internal/history`; cache ownership and
eviction belong in `internal/cache`. Application code assembles query results and
transport-specific continuation actions. Original source records remain the
authority for evidence bodies.

Release builds inject `package.json`'s version into `internal/app.Version` using
Go linker flags. Direct source builds default to `dev`; the MCP implementation
version uses the same value, while `schema_version` stays independent. Client
configuration editing is tested against temporary fixtures rather than the
developer's actual configurations. See [onboarding](ONBOARDING.md) for supported
client formats, scope locations, and discovery preview limits.
