- **Purpose**: High-level architecture map for safe feature placement and change scoping.
- **Last verified**: 2026-12-17
- **Source**: mixed

## Identity
- [reported] Project name: `Codesight`.
- [observed] Runtime type: single-binary Go CLI (`cmd/cs/main.go`) with reusable engines under `pkg/*`.
- [reported] Stable public surface: CLI only.
- [reported] `pkg/*` packages are not treated as stable external API contracts.

## Layer Model

```text
User shell / agent
  -> cmd/cs (Cobra command layer)
    -> pkg/keyword (local keyword index: SQLite FTS5, refresh, BM25 search)
      -> pkg (walker.go: strict scan) + pkg/ignore (file discovery)
    -> pkg/extract (tree-sitter symbol extraction)
    -> pkg/lsp (refs/callers/implements over JSON-RPC stdio)
      -> external language servers (gopls, pylsp, jdtls, tsserver, rust-analyzer, clangd)
```

- [observed] Command wiring remains centralized in `cmd/cs/main.go`.
- [observed] `pkg/keyword` orchestrates scan -> refresh the SQLite index -> BM25 search; it makes no network call.
- [observed] `pkg/extract` and `pkg/lsp` are engine layers consumed by CLI handlers.

## External Integrations

| Integration | Usage | Runtime impact | Source |
|---|---|---|---|
| Language servers | refs/callers/implements | `refs` may fallback to grep; callers/implements fail fast | observed (`pkg/lsp/*.go`, `cmd/cs/main.go`) |

## State and Data Boundaries
- [observed] The keyword index is one SQLite file per worktree under `${CODESIGHT_STATE_DIR:-~/.codesight}/index/<hash of the worktree root>/` (`pkg/keyword`).
- [observed] Retired `db.*`/`embedding.*` settings and their `CODESIGHT_*` variables are ignored and warn on stderr only when set (`pkg/config/config.go`).
- [observed] Ignore fingerprint combines defaults + `.gitignore` + `.csignore` + extra patterns (`pkg/ignore/matcher.go`).
- [observed] LSP lifecycle metadata is persisted under `${CODESIGHT_STATE_DIR:-~/.codesight}` (`pkg/lsp/lifecycle.go`).

## Dominant Architectural Patterns
- [observed] Command-handler split: CLI parsing/wiring in `cmd/cs`; behavior in `pkg/*`.
- [observed] Deterministic output and error text are test-locked in command and engine tests.
- [observed] Fail-safe LSP behavior: grep fallback for `refs`; strict dependency on LSP for `callers`/`implements`.
- [observed] Environment-first runtime configuration via `CODESIGHT_*` variables.

## Open Items
- [observed] `TODO:` identify authoritative non-release CI gate source for GitLab-hosted repo.
