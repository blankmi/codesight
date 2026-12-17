- **Purpose**: Inventory of executable entrypoints and their side effects/dependencies.
- **Last verified**: 2026-12-17
- **Source**: mixed

## Runtime Entrypoints

| Type | Location | Entrypoint | Behavior | Source |
|---|---|---|---|---|
| CLI binary | `cmd/cs/main.go` | `main()` -> Cobra `rootCmd.Execute()` | primary runtime surface | observed |

## CLI Command Surface

| Command | Handler | Core dependencies | External dependency profile | Source |
|---|---|---|---|---|
| `index [path]` | `runIndex` | `pkg/keyword` refresh, ignore matcher | local filesystem + SQLite index file; no network | observed |
| `search <query>` | `runSearch` | `pkg/keyword` search, ignore matcher | local filesystem + SQLite index file; no network | observed |
| `extract -f -s` | `runExtract` | `pkg/extract` | local filesystem + tree-sitter libs | observed |
| `refs <symbol>` | `runRefs` | `pkg/lsp` refs engine | LSP preferred; grep fallback if unavailable | observed |
| `callers <symbol>` | `runCallers` | `pkg/lsp` callers engine | requires LSP binary; no grep fallback | observed |
| `implements <symbol>` | `runImplements` | `pkg/lsp` implements engine | requires LSP binary; no grep fallback | observed |
| `status [path]` | `runStatus` | `pkg/keyword` status | local index files under the state dir | observed |
| `clear [path]` | `runClear` | `pkg/keyword` index removal (`--orphans`: indexes of deleted worktrees) | local index files (destructive operation) | observed |
| `completion` | Cobra-generated | shell completion script generation | no network dependency | observed |

## Non-Entrypoints (Explicitly Not Present)
- [observed] No HTTP server entrypoints in production code.
- [observed] No SOAP endpoints, message listeners, or scheduler/cron runtime entrypoints.
- [observed] No migration CLI or schema migration runner.

## Safety Notes for Agents
- [observed] `clear` deletes the local keyword index of the worktree (with `--orphans`, those of deleted worktrees) and is destructive; it never touches remote stores.
- [observed] `index/search/status/clear` use only local files and need no network or external service.
- [reported] Team reports no shared production `cs` index currently; destructive commands still require explicit task intent.
- [observed] `refs` precision depends on LSP availability (LSP results vs grep fallback).
- [observed] `callers` and `implements` fail without language server binaries.
