# Development layout

```text
cmd/sa/                  Executable entry, process signals, exit diagnostics
internal/app/            CLI and MCP adapters, shared query execution
  app.go                 Public application entry
  cli_options.go         CLI parsing and option validation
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
internal/cache/          Bounded metadata cache and platform-specific locking
docs/                    Usage and development documentation
examples/                Client configuration examples
```

Tests live next to the implementation they exercise. The root directory holds
module configuration and the bilingual README files. Build output in `bin/` and
local validation artifacts in `.build/` are ignored by Git.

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
