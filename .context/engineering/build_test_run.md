- **Purpose**: Canonical build/test/run workflow and developer environment requirements.
- **Last verified**: 2026-12-17
- **Source**: mixed

## Quick Commands
- [verified] Build: `make build`
- [verified] Unit tests: `go test ./...`
- [verified] Make test wrapper: `make test`
- [verified] Smoke run: `bin/cs --help`
- [verified] Lint: `make lint`

## Verified Results (2026-12-17)
- [verified] `make build BUILD_DIR=<temp dir>` passed (a plain `make build` writes `bin/cs`).
- [verified] `go vet ./...` and `go test -count=1 ./...` passed across all packages.
- [verified] `make lint` (golangci-lint v2.16.0) reports 4 baseline findings: `errcheck` at `pkg/lsp/daemon_unix.go:412` and `:817`, `QF1001` at `pkg/extract/list_test.go:88`, `QF1012` at `pkg/lsp/formatter.go:72`.
- [verified] `gofmt -l` lists `pkg/engine/budget_test.go` (baseline).
- [verified] `cs index`, `cs search`, `cs status`, `cs <query>`, `cs config` and `cs init` ran against the repository with a temporary `CODESIGHT_STATE_DIR`, with no Milvus or Ollama running.

## Prerequisites
- [reported] Minimum Go toolchain is `1.25.7`.
- [observed] `index/search/status/clear` use a local SQLite file under `${CODESIGHT_STATE_DIR:-~/.codesight}/index/` and need no external service or network.
- [observed] `refs/callers/implements` require language server binaries (`gopls`, `pylsp`, `jdtls`, `typescript-language-server`, `rust-analyzer`, `clangd`).

## Environment Variables

| Variable | Purpose | Default | Source |
|---|---|---|---|
| `CODESIGHT_STATE_DIR` | LSP state root | `${HOME}/.codesight` | observed (`pkg/lsp/lifecycle.go`) |
| `CODESIGHT_GRADLE_JAVA_HOME` | optional Gradle JDK override for jdtls | unset | observed (`cmd/cs/main.go`) |

## Required Validation Sequence for Agent Changes
1. [reported] Run all available checks before merge unless task says otherwise.
2. [observed] Minimum baseline sequence: `go test ./...`, `make build`, `make lint`.

## Known Runtime Caveats
- [observed] `refs` may fallback to grep when LSP is unavailable; `callers` and `implements` fail fast without LSP.
- [observed] The retired `CODESIGHT_DB_*`, `CODESIGHT_OLLAMA_HOST`, `CODESIGHT_EMBEDDING_MODEL` and `CODESIGHT_OLLAMA_MAX_INPUT_CHARS` variables are ignored; whenever configuration is loaded, `cs` prints a stderr warning for each one that is set (likewise for a config file that sets a retired key), and some commands load the configuration more than once, so a warning can appear more than once.
- [reported] Team reports no shared production `cs` index currently; destructive index operations still require explicit intent.

## Open Items
- [observed] `TODO:` identify authoritative non-release CI gate source for GitLab-hosted repository.
