# codesight (`cs`)

Unified code intelligence CLI for large codebases. `cs` provides a single-call retrieval front door (`cs <query>`) that routes, ranks, and budgets code intelligence from symbol extraction, references, callers, and implementations — replacing multi-step agent retrieval. It also includes keyword search over a local index (`search`, with `index`, `status`, `clear` to manage it), surgical symbol extraction (`extract`), LSP-powered syntax checks (`check`), LSP-powered navigation (`refs`, `callers`, `implements`), project configuration (`init`, `config`), and LSP daemon lifecycle tooling (`lsp`).

## Project status: no longer developed

Development stopped in December 2026. The code is kept as a reference; the commands work as documented below, with the limits listed here.

A final evaluation on a 5,700-file Java codebase and on this repository found no advantage over `rg` plus file reads that would justify further work:

- **Keyword search (`cs search`)** needs no service and refreshes its index on every search. On held-out queries the expected file was in the top 5 for 9 of 11 Go queries, but only for 7 of 21 Java queries.
- **Embeddings did not close the gap.** Adding `bge-m3` vectors with rank fusion changed the Java top-5 result by +3/−2 queries and the Go result by +1/−1, at 12 minutes of indexing for the Java codebase. Milvus and Ollama support was removed for that reason, and because a central index was stale after every branch switch.
- **LSP navigation is correct only in the simple cases.** `cs implements` and `cs callers` on uniquely named methods were correct, including `--depth 2`, method references and lambdas. For those names `rg` finds the same sites.
- **Results go stale after edits.** `cs` does not notify the language server of file changes (`didChange`, `didChangeWatchedFiles`), so a new caller is not found, and in Go a removed one is still reported, until `cs lsp restart`.
- **Ambiguous names cannot be selected.** Overloads, interface methods and same-named methods in one directory or package stay ambiguous; `--path` on `callers` cannot narrow to one definition, and in one case answered for a different definition without a warning. Constructors cannot be queried with `cs callers`.
- **Fallback messages mislead.** With a running language server, the text fallback for Lombok accessors still suggests installing one. References from non-code files such as `.xhtml` templates are found only by text search.
- **Cost in practice.** On six "what would I have to touch if this changed?" tasks, `rg` reached the same answers with fewer lines read on all six and fewer commands on four. The tasks used names declared in several classes, the case that hits the limit above; it is a small sample.
- **Adoption.** A separate CLI helps only when every agent is instructed to use it and follows that instruction, which is a standing cost that built-in search does not have.

The benchmark below predates this evaluation and measured the earlier embedding-based search.

> **Benchmark results (Opus 4.6, 250K LOC Java codebase, 24 agent invocations; measured with the earlier embedding-based `cs search`, before the local keyword index):**
> - Conceptual queries ("how does auth work?"): **51% faster, 25% cheaper, 69% fewer tool calls** vs no instructions
> - `cs search` + `cs extract` replaced blind 56-call agent exploration with targeted 17-call workflows
> - `cs extract` reduced file-reading from 22-32 full-file reads to 7-8 targeted symbol extractions (**75% fewer**)
> - Lexical/reference/symbol queries: Grep was already optimal, so instructions neither helped nor hurt
> - Total across all query types: **22% cost reduction, 40% faster**
>
> Grep handles exact lookups. `cs search` fills the conceptual gap: "how does X work?" across a large codebase, by ranking files on the words of the query, of paths and of identifiers. `cs extract` reads one symbol without loading entire files. `cs check` adds fast syntax-error feedback, and `cs refs`/`callers`/`implements` add cross-file navigation on top.

## How it works

`cs` has five complementary workflows:

### Unified retrieval (`cs <query>` / `cs query`)

No external services required for symbol, path, and text queries. LSP daemon recommended for references, callers, and implementations.

`cs <query>` is the default retrieval front door. It classifies the query (symbol, path, text, or AST), fetches the definition via Tree-sitter, resolves references/callers/implementations via LSP in parallel, scores and ranks evidence, slices long definitions to fit an adaptive line budget, and returns LLM-facing Markdown — all in one call.

```bash
cs Authenticate                       # symbol lookup + refs (+ callers with LSP)
cs auth.Login --depth 2               # deeper caller expansion
cs pkg/auth.go                        # path discovery
cs "connection refused"               # text search
cs Authenticate --budget large        # more context
cs query Authenticate --mode symbol   # explicit routing
```

A text query first looks for the literal text. Only when that finds nothing does it fall back to the keyword index of the worktree (see below), which is built or refreshed at that moment. Symbol, path, and literal-text hits never open or refresh the index.

### Keyword search and the local index (`cs search`, `cs index`, `cs status`, `cs clear`)

No server and no embedding model required. `cs search <query>` ranks the files of the worktree with BM25 over their path, their identifiers, and their text, and prints for each file the matched line ranges, the enclosing symbol where the language is supported, and the matched lines. A file that matches only on its path is listed as `(path match)` with no snippet. A file ranked by the index with no matching line in its current content is listed as `(matched in index; no line located)`. Results are labelled `source: keyword`. Test, documentation and generated files are ranked lower than source files by default; use `--path` or `--ext` to target them when that is what you want. Results are candidate files to check, not answers.

1. **Index location**: one SQLite file per worktree, outside the repository: `${CODESIGHT_STATE_DIR:-~/.codesight}/index/<hash of the worktree root>/index.db`. Worktrees of the same repository get separate indexes. The worktree root is the project root from `.codesight/` when there is one, otherwise the nearest parent directory containing `.git` (a directory, or the file of a linked worktree), otherwise the current directory (or the path argument of `cs index`, `cs status` and `cs clear`). Running from a subdirectory therefore uses the same index, and the `--path` of `cs search` and `cs <query>` only filters results; it never selects another index.
2. **Whole files**: every text file that `.gitignore` and `.csignore` do not exclude is indexed as one document, whatever its language. Symlinks are not followed. Binary files and files over 1 MiB are noted but not indexed.
3. **Identifier words**: `startDueDiligenceProcess` and `HTTPServer` are also indexed, and queried, as `start due diligence process` and `http server`, so natural-language queries find code names. The original terms are searched as well.
4. **Refresh on every search**: each `cs search`, and each text query that reaches the index, first reconciles the index with the working tree. It compares size and modification time, re-hashes files that differ, and drops files that vanished or are now ignored. The first search in a worktree builds the index; later ones cost a directory walk plus the changed files. Branch switches, other worktrees, and uncommitted edits need no manual step.
5. **Complete or not at all**: if the tree cannot be read completely (for example an unreadable directory), the search fails with an error and the index is left unchanged; it never falls back to old results. Two `cs` processes in the same worktree wait for each other, and fail with an error after 30 seconds.
6. **Checked on display**: result files are hashed again before they are shown. A file that changed since it was indexed is re-indexed and the search is repeated once.

Known limit: an edit that keeps the file size and the modification time and introduces new terms is not found by a search for those new terms, because the stale entry is never a candidate. It is caught when a search selects that file for another term. `cs index --force` hashes every file and recovers from it.

`cs index` is an optional warm-up that builds or refreshes the index and prints what it did. `cs status` reports the index file, file count, size, last refresh, and the pages SQLite keeps for reuse (`Reusable pages`, as a share of the database's own page count; it does not promise that the file would shrink). It also lists the indexes of other worktrees under the state directory, marking those whose worktree no longer exists, with the index directory and a total for the orphans. `cs clear` deletes the index of this worktree only; `cs clear --orphans` removes the indexes of worktrees that no longer exist.

### Symbol extraction (`cs extract`)

No external services required. `cs extract` uses tree-sitter to extract a named symbol from a file or directory and returns either raw source or structured JSON.

In benchmarks, agents using `cs extract` replaced 22-32 full-file reads with 7-8 targeted symbol extractions during conceptual work.

### LSP checks and navigation (`cs check`, `cs refs`, `cs callers`, `cs implements`)

Requires a language server binary such as `gopls`, `jdtls`, `pylsp`, `typescript-language-server`, `rust-analyzer`, or `clangd`.

- `cs check` opens files through LSP and reports error diagnostics for fast syntax feedback.
- `cs refs` is LSP-first and falls back to grep if LSP startup fails or no supported LSP language is detected.
- `cs callers` and `cs implements` require LSP and fail fast with install guidance.
- On macOS and Linux, `cs` reuses background LSP daemons to avoid repeated cold starts.

### Project config and daemon operations (`cs init`, `cs config`, `cs lsp`)

- `cs init` scaffolds `.codesight/config.toml` and `.codesight/.gitignore`
- `cs config` prints the effective configuration and the source of each value
- `cs lsp warmup|status|restart|cleanup` manages warmed LSP daemons directly

## Supported languages

| Feature | Languages |
|---|---|
| Keyword index (`cs search`) | Any text file |
| Enclosing symbol in `cs search` results | Go, TypeScript, JavaScript, Python, Java, Rust, C++, XML, HTML |
| Symbol extraction (extract) | Go, TypeScript, JavaScript, Python, Java, Rust, C++, XML, HTML |
| LSP navigation and daemon management | Go (`gopls`), Python (`pylsp`), Java (`jdtls`), TypeScript/JavaScript (`typescript-language-server`), Rust (`rust-analyzer`), C/C++ (`clangd`) |

Files in other languages are searchable but their results carry no symbol name.

## Quick start

### Prerequisites

Works locally with no external services:
- `cs <query>` (symbol, path, and text modes)
- `cs search`, `cs index`, `cs status`, `cs clear` (local keyword index)
- `cs extract`
- `cs init`
- `cs config`

Requires external services:
- LSP checks and navigation (`cs check`, `cs refs`, `cs callers`, `cs implements`, `cs lsp`): a language server for your language

State is kept under `CODESIGHT_STATE_DIR` (default `~/.codesight`): LSP daemon state and the keyword indexes. Persist it to keep warm daemons and indexes across runs.

### Build and validate

```bash
make build
go test ./...
make lint

# Optional wrapper around tests
make test

# Smoke test the binary
bin/cs --help
```

### Initialize project config

```bash
cs init /path/to/repo
cs config /path/to/repo
```

`cs init` is safe to re-run. If `.codesight/config.toml` already exists, it leaves it unchanged.

### Index a codebase (optional warm-up)

```bash
cs index                    # build or refresh the index of this worktree
cs index /path/to/repo
cs index --force            # hash every file, not only those whose size or mtime changed
```

`cs search` builds and refreshes the index by itself, so this step is optional. `cs index` prints what the refresh did (files scanned, unchanged, hashed, added, updated, removed, skipped). The former `--branch` and `--commit` flags no longer exist: the index records neither, and using them fails with the unknown-flag error.

### Search

```bash
cs search "authentication middleware"
cs search "database connection pool" --ext .go
cs search "error handling" --path ./pkg/lsp --limit 5
```

`--path` and `--ext` only filter the results; they never narrow what is indexed. `--limit` counts files. Exit status is 1 when nothing matches or when the index cannot be refreshed completely.

### Check status

```bash
cs status
```

`cs status` does not create an index. Without one it says so and shows where it would be.

### Clear index

```bash
cs clear
```

`cs clear` deletes the index file of this worktree and nothing else; it does not touch other worktrees' indexes or any remote store. Without an index it reports that and exits 0.

```bash
# Remove the indexes of worktrees that no longer exist
cs clear --orphans

# List what would be removed, delete nothing
cs clear --orphans --dry-run
```

`--orphans` removes orphaned indexes only (the ones `cs status` marks as orphans): it never touches the index of the current worktree and is not combined with the normal clear in one call, so run `cs clear` separately for this worktree. It takes no path argument, and `--dry-run` is accepted only together with `--orphans`. `--dry-run` lists candidates and deletes nothing; it never opens a database, so it cannot tell which indexes are busy or unreadable, and the real run skips those (the preview says so). For each index it prints the worktree root, the index directory and the size, then a total; with nothing to remove it says so and exits 0. Nothing is removed automatically: `cs search`, `cs index` and `cs status` never sweep orphans.

An index is removed only when its `root` marker is an absolute path whose hash is the directory name and the worktree is certainly gone (`ENOENT`; a permission or I/O error leaves it alone). The check is repeated while holding the index's write lock, the lock a refresh takes, so an index whose worktree was just recreated is kept. Only the index's own files are deleted (`index.db`, its `-wal` and `-shm`, `root`, stale `root.tmp-*`), and the directory only if it is then empty; if other files are there it stays and is reported. Directories that cannot be verified, or whose index is busy or unreadable, are skipped and listed. A symlinked index directory, root marker, `index.db`, `-wal` or `-shm` is never followed: that index is skipped and nothing is opened or removed.

### Unified query

```bash
cs Authenticate                          # symbol + refs (+ callers with LSP)
cs Authenticate --depth 2 --budget large # deeper callers, more context
cs pkg/auth.go                           # path discovery
cs "connection refused"                  # text search
cs query Authenticate --mode symbol      # explicit subcommand + mode
```

### Extract a symbol

```bash
cs extract -f ./pkg/lsp/refs.go -s NormalizeRefKind
cs extract -f ./pkg/lsp/refs.go -s NormalizeRefKind --format json
```

### Check syntax errors

```bash
cs check ./cmd/cs/check_command.go
cs check ./cmd/cs/check_command.go ./pkg/lsp/check.go
cs check ./cmd/cs
```

### Find references

```bash
cs refs NormalizeRefKind
cs refs NormalizeRefKind --path ./pkg/lsp
cs refs NormalizeRefKind --kind function
```

### Find callers

```bash
cs callers runSearch
cs callers runSearch --path ./cmd/cs --depth 2
```

### Find implementations

```bash
cs implements Store
cs implements Store --path ./pkg
```

### Manage LSP daemons

```bash
cs lsp warmup /path/to/repo
cs lsp status /path/to/repo
cs lsp restart /path/to/repo
cs lsp cleanup
```

## Command reference

All commands support `-v, --verbose`.

| Command | Signature | Notes |
|---|---|---|
| `cs <query>` | `cs <query> [--path <dir>] [--depth <n>] [--budget auto\|small\|medium\|large] [--mode auto\|symbol\|text\|ast\|path]` | Unified retrieval front door; also available as `cs query <query>` |
| `cs index` | `cs index [path] [--force]` | Builds or refreshes the local keyword index; `--force` hashes every file |
| `cs search` | `cs search <query> [--path <dir>] [--ext .go,.ts] [--limit <n>]` | Keyword search with automatic refresh; `--path`/`--ext` filter results only |
| `cs status` | `cs status [path]` | Reports index file, file count, size, last refresh, and other worktrees' indexes |
| `cs clear` | `cs clear [path]` | Deletes the local index of this worktree |
| `cs clear --orphans` | `cs clear --orphans [--dry-run]` | Deletes the local indexes of worktrees that no longer exist |
| `cs extract` | `cs extract -f <file-or-dir> -s <symbol> [--format raw|json]` | AST-based symbol extraction |
| `cs check` | `cs check <path> [path...]` | LSP-powered syntax-error feedback for one or more files or a small directory |
| `cs refs` | `cs refs <symbol> [--path <dir>] [--kind <kind>]` | `--kind`: `function`, `method`, `class`, `interface`, `type`, `constant` |
| `cs callers` | `cs callers <symbol> [--path <dir>] [--depth <n>]` | Incoming call hierarchy; depth defaults to `1` |
| `cs implements` | `cs implements <symbol> [--path <dir>]` | Type or interface implementations |
| `cs init` | `cs init [path]` | Creates `.codesight/config.toml` and `.codesight/.gitignore` |
| `cs config` | `cs config [path]` | Prints effective config values and their provenance |
| `cs lsp` | `cs lsp [command]` | LSP daemon lifecycle operations |

### `cs lsp` subcommands

| Command | Signature | Notes |
|---|---|---|
| `cs lsp warmup` | `cs lsp warmup [path]` | Starts or reuses the daemon for the detected workspace language |
| `cs lsp status` | `cs lsp status [path]` | Shows daemon PID, health, uptime, and log path |
| `cs lsp restart` | `cs lsp restart [path]` | Restarts the daemon for the detected workspace language |
| `cs lsp cleanup` | `cs lsp cleanup` | Removes orphaned daemon artifacts |

## Search output format

Search results are plain text and intentionally compact:

```text
[1] internal/auth/middleware.go:42-86 (score: 0.87)
    function - func AuthMiddleware(next http.Handler) http.Handler {

[2] internal/db/pool.go:15-52 (score: 0.82)
    function - func NewConnectionPool(cfg PoolConfig) (*Pool, error) {
```

## Configuration

Codesight loads configuration in this order:

1. Built-in defaults
2. `~/.codesight/config.toml`
3. The nearest `.codesight/config.toml` from the target path upward
4. `CODESIGHT_*` environment variables

Use `cs config [path]` to inspect the final values and where they came from.

### Example project config

```toml
project_root = ".."

[index]
warm_lsp = true

[lsp.daemon]
idle_timeout = "15m"
warmup_probe_timeout = "30s"

[lsp.go]
build_flags = ["-tags=integration"]

[lsp.java]
gradle_java_home = "/path/to/jdk"
timeout = "90s"
# Extra jdtls launch arguments:
args = []
# Lombok javaagent for jdtls. Without it, Lombok-generated members are
# invisible and cross-file method refs return 0 results. Default "" detects
# Lombok in the project build files and injects the newest agent jar found in
# the local Gradle/Maven caches; "off" disables; a path uses that jar.
lombok = ""
```

Notes:
- `project_root` is resolved relative to the `.codesight` directory unless set via `CODESIGHT_PROJECT_ROOT`.
- `index.warm_lsp` currently pre-warms Java workspaces after `cs index`; for other languages it is a no-op.
- `cs init` generates a language-aware starter config when it detects Go, Java, Rust, or TypeScript project files.
- `cs init` also creates `.codesight/.gitignore` with `lsp/` so daemon state is not committed.

### Environment variables

| Variable | Config key | Default / behavior |
|---|---|---|
| `CODESIGHT_STATE_DIR` | `state_dir` | runtime default is `${HOME}/.codesight` |
| `CODESIGHT_GRADLE_JAVA_HOME` | `lsp.java.gradle_java_home` | unset |
| `CODESIGHT_LSP_DAEMON_IDLE_TIMEOUT` | `lsp.daemon.idle_timeout` | `10m` |
| `CODESIGHT_LSP_DAEMON_WARMUP_PROBE_TIMEOUT` | `lsp.daemon.warmup_probe_timeout` | unset |
| `CODESIGHT_PROJECT_ROOT` | `project_root` | unset |

Milvus and Ollama support was removed. The `db.*` and `embedding.*` config keys and the `CODESIGHT_DB_TYPE`, `CODESIGHT_DB_ADDRESS`, `CODESIGHT_DB_TOKEN`, `CODESIGHT_DB_COLLECTION_NAME`, `CODESIGHT_OLLAMA_HOST`, `CODESIGHT_EMBEDDING_MODEL` and `CODESIGHT_OLLAMA_MAX_INPUT_CHARS` variables have no effect: they are not shown by `cs config` and not written by `cs init`. Whenever configuration is loaded, `cs` prints a warning line on stderr for each of them that is explicitly set, in a config file or in the environment, and stays silent otherwise. Some commands load the configuration more than once, so a warning can appear more than once. Remove them to silence the warning. `cs` makes no network connection: the keyword index is a local file and LSP servers are reached over stdio or a local unix socket.

`cs` also supports a root-level `.csignore` file. Its patterns are additive with `.gitignore` and apply to indexing, search result filtering, extraction, refs fallback, LSP result filtering, and language detection within the target root.

## Docker and container runtime model

For `cs refs`, `cs callers`, `cs implements`, and `cs lsp`:

- LSP servers run as child processes in the same runtime as `cs`
- Transport is stdio JSON-RPC only
- `host.docker.internal` is not relevant for LSP transport
- Persisting `CODESIGHT_STATE_DIR` allows warm daemon reuse across container runs

### Warm reuse

```bash
docker run --rm -it \
  -v "$(pwd):/workspace" \
  -v codesight_state:/state \
  -e CODESIGHT_STATE_DIR=/state \
  -w /workspace \
  your-image \
  cs refs NormalizeRefKind --path /workspace
```

### Cold start

```bash
docker run --rm -it \
  -v "$(pwd):/workspace" \
  -w /workspace \
  your-image \
  cs refs NormalizeRefKind --path /workspace
```

Without a mounted state directory, the commands are still correct; they just start from a cold LSP state each time.

## Index lifecycle

- One index file per worktree: `${CODESIGHT_STATE_DIR:-~/.codesight}/index/<hash of the canonical worktree root>/index.db`, never inside the repository
- Freshness is defined by file content alone; no commit or branch is stored, so branch switches, other worktrees, and uncommitted edits need no special handling
- Every search reconciles the index with the working tree first; there is no time-based cache
- A change of the index format or tokenizer version rebuilds the index on the next search
- `cs status` reports the index and lists other indexes under the state directory, flagging orphans whose worktree no longer exists and printing each orphan's index directory; `cs clear --orphans` removes them (`--dry-run` previews), and nothing removes them automatically

## Architecture

```text
cmd/cs/                Cobra command wiring
pkg/
├── engine/            Unified query router, scoring, budgeting, and rendering
├── config/            Config loading, precedence, and provenance
├── keyword/           Local keyword index: SQLite FTS5 storage, refresh, BM25 search
├── snippet/           Bounds the width of matched lines before display
├── splitter/          Language names and tree-sitter grammars by file extension
├── extract/           Symbol extraction engine
├── lsp/               Navigation engines and daemon lifecycle
├── ignore/            .gitignore + .csignore matching
└── walker.go          Strict, ignore-aware file scan used by the keyword index
```

Packages live under `pkg/`, not `internal/`, so other tools can import codesight as a library.

## Agent integration

Agent tool selection should usually be driven by project instruction files. Skills are optional reference material, not the main routing mechanism.

### Step 1: add project instructions

Different agents have different failure modes, so each template is tuned accordingly. Copy the matching template into the instruction file that your agent loads automatically:

| Agent | Instruction file | Template | Tuned for |
|---|---|---|---|
| Claude Code | `CLAUDE.md` | [TPL_CLAUDE.md](TPL_CLAUDE.md) | Tends to over-read for “confidence” and sometimes skips tools — template enforces `cs <query>` as the default retrieval front door |
| Codex | `AGENTS.md` | [TPL_AGENTS.md](TPL_AGENTS.md) | Tends to overuse `read_file` and chain grep-read loops — template enforces strict `cs`-first retrieval policy |
| Antigravity CLI (`agy`) | `GEMINI.md` (Antigravity also reads `AGENTS.md`) | [TPL_GEMINI.md](TPL_GEMINI.md) | Tends to overuse search for simple lookups — template routes all first-pass retrieval through `cs <query>` |

All three templates share the same routing logic:

| Intent | Tool |
|---|---|
| Any code retrieval (first pass) | `cs <query>` |
| Conceptual / architectural discovery | `cs search “<query>”` |
| Raw symbol body | `cs extract -f <file> -s <symbol>` |
| Shell fallback (after cs says to) | `grep` / `tail` |
| Execution (tests, builds, git) | shell tools |


> [!IMPORTANT]
> Keep context-dependent `cs` workflows project-scoped. `cs <query>`, `cs search`, `cs index`, `cs status`, `cs clear`, `cs refs`, `cs callers`, `cs implements`, and `cs lsp` depend on workspace-specific context such as project path, index state, and installed language servers, so those instructions belong in project-level files. Tree-sitter-based symbol extraction such as `cs extract` can be enabled in global instructions, but only if the global rule is explicit about that narrower scope and does not route agents into the project-context-dependent commands above.

### Step 2: allow `cs` commands

Agents generally need shell permission to run `cs`.

**Claude Code**: allow `Bash(cs *)` in project or user settings.

**Codex**: add a project or user `prefix_rule` for `["cs"]`.

**Antigravity CLI (`agy`)**: review `cs` commands when Antigravity prompts for approval.

`cs search` needs no network. It writes its index under `CODESIGHT_STATE_DIR` (default `~/.codesight`), so a sandbox must allow writes there.

### Step 3: optional skill files

Prebuilt skill files are available if you want additional agent-facing reference docs:

| Agent | Skill file | Install |
|---|---|---|
| Claude Code | `agent-skills/claude-code/cs/SKILL.md` | Copy into `.claude/skills/cs` or `~/.claude/skills/cs` |
| Antigravity CLI (`agy`) | `agent-skills/antigravity/cs/SKILL.md` | Copy the `agent-skills/antigravity/cs` directory into `.agents/skills/cs` (workspace) or `~/.gemini/config/skills/cs` (global) |
| Codex | `agent-skills/codex/cs/SKILL.md` | Reference from `AGENTS.md` or place alongside project instructions |

### Verification

Ask the agent:
- `Where is authentication handled?` -> should start with `cs Authenticate` or `cs search`
- `What does processPayment do?` -> should use `cs processPayment`
- `Who calls processPayment?` -> should use `cs processPayment --depth 2`
- `Extract SecurityConfig from SecurityConfig.java` -> should use `cs SecurityConfig` or `cs extract`

If the agent falls back to broad grep and full-file reads for first-pass retrieval, check both the project instructions and the shell permission allowlist.

## License

MIT
