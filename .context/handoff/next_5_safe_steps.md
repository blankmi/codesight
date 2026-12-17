- **Purpose**: Low-blast-radius transition steps from archaeology to first agentic implementation.
- **Last verified**: 2026-12-17
- **Source**: mixed

1. **Fix one existing lint baseline issue in tests (single-file scope), such as the `QF1001` finding in `pkg/extract/list_test.go`.**
- **Why safe**: test-only, behavior-preserving, and easy to revert.
- **Read first**: `/.context/engineering/build_test_run.md`, `/.context/risk/risk_register.md`.
- **Verify success**: `make lint` reports one fewer issue and `go test ./...` remains green.

2. **Add one CLI regression test covering destructive `cs clear` behavior contracts (against a temporary `CODESIGHT_STATE_DIR` only).**
- **Why safe**: command test-only hardening, no mutation of real indexes.
- **Read first**: `/.context/codebase/entrypoints.md`, `/.context/risk/risk_register.md`.
- **Verify success**: `go test ./cmd/cs -run Clear` (or full `go test ./cmd/cs`) passes.

3. **Add a focused test for `pkg/ignore` handling of `.csignore` relative vs absolute path cases.**
- **Why safe**: contained logic in a mature module; no multi-module blast radius.
- **Read first**: `/.context/architecture/module_map.md`, `/.context/engineering/build_test_run.md`.
- **Verify success**: `go test ./pkg/ignore` and `go test ./...` pass.

4. **Prepare (but do not merge) a dependency-refresh proposal branch for one indirect cluster (`x/sys`, `x/text`).**
- **Why safe**: isolated change set with clear rollback path and no feature mixing.
- **Read first**: `/.context/codebase/dependency_report.md`, `/.context/engineering/ci_cd.md`.
- **Verify success**: isolated dependency-only diff plus green `go test ./...`, `make build`, and `make lint`.
