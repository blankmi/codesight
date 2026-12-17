- **Purpose**: Dependency baseline, staleness pressure, and dependency-related risks.
- **Last verified**: 2026-12-17
- **Source**: mixed

## Key Dependencies (from `go.mod`)

| Module | Current | Role | Update snapshot | Source |
|---|---|---|---|---|
| `github.com/spf13/cobra` | `v1.10.2` | CLI framework | no update reported in targeted check | mixed |
| `modernc.org/sqlite` | `v1.59.0` | local keyword index storage (SQLite FTS5) | not checked | observed |
| `github.com/smacker/go-tree-sitter` | `v0.0.0-20240827094217-dd81d9e9be82` | AST parsing/chunking/extract | no update reported in targeted check | mixed |
| `golang.org/x/sys` (indirect) | `v0.13.0` | OS primitives | `v0.42.0` available | mixed |
| `golang.org/x/text` (indirect) | `v0.13.0` | text/i18n primitives | `v0.35.0` available | mixed |

## Tooling Dependencies
- [observed] Lint tool is invoked ad hoc via `golangci-lint@v1.64.5` (`Makefile`).
- [observed] No repo-local `golangci-lint` config file was found (`.golangci.yml/.yaml/.toml` absent).

## Verified Dependency Checks
- [verified] Ran `go list -m -u all` and confirmed broad transitive dependency drift.
- [verified] Ran targeted `go list -m -u` checks for direct and high-risk transitive modules listed above.

## Known Risks
- [observed] The Milvus SDK and its gRPC/protobuf stack were removed; `go list -m all` lists 54 modules.
- [observed] No automated dependency or vulnerability scanning workflow is defined in repo CI.
- [reported] Dependency upgrade decisions are owned by the engineering team.

## Agent Upgrade Policy
- [reported] Agents may propose dependency upgrades in feedback.
- [reported] Agents should not perform broad unscoped dependency refreshes unless explicitly requested.
- [observed] Keep dependency bumps isolated from feature work to simplify rollback.

## Suggested Upgrade Strategy (future scoped task)
1. [observed] Start with low-blast-radius indirect upgrades (`x/sys`, `x/text`) in a dedicated branch.
2. [observed] Re-run `go test ./...`, `make build`, and `make lint` after each upgrade cluster.
