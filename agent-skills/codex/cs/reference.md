# CodeSight CLI Reference

## Commands

### `cs <query>` (unified retrieval)

Single-call retrieval front door. Routes internally to symbol lookup, path discovery, text search, or AST search. Returns ranked, budgeted Markdown with definition, references, callers, and implementations.

```bash
# Symbol lookup with references and callers
cs Authenticate

# Deeper caller expansion
cs auth.Login --depth 2

# Path discovery
cs pkg/auth.go

# Text / error search
cs "connection refused"

# More context
cs Authenticate --budget large

# Explicit subcommand with mode override
cs query Authenticate --mode symbol

# Scope to a subdirectory
cs Authenticate --path ./pkg/auth
```

**Flags:**
- `--path <dir>` — scope to subdirectory or file
- `--depth <n>` — caller/dependency expansion depth (default 1)
- `--budget auto|small|medium|large` — output size target (default auto)
- `--mode auto|symbol|text|ast|path` — override query classification (default auto)
- `-v, --verbose` — also print ranking scores and reasons

Path queries return the same outline as `cs list`. Each reference list names its source: `lsp` results are semantic, `grep` results are text matches, `keyword` results are files ranked by the words of the query (used when a text query has no literal match; it builds or refreshes the local index first). A query that finds nothing, or a path with no outline, prints a miss report (with the outcome of the text and keyword steps) and exits with status 1. `No Definition` means the definition lookup failed and only fallback matches are shown; the `source:` label says whether they are grep text matches or keyword-ranked files. It exits 0 and the matches need verifying.

### `cs search <query>`

Keyword search over the local index of the worktree. No server is needed. The index is built on the first search and reconciled with the working tree on every search, so edits, branch switches and other worktrees need no manual step. Each result is a file with its matched line ranges, the enclosing symbol where the language is supported, and the matched lines; a file that matched only on its path is shown as `(path match)` with no snippet. A file ranked by the index with no matching line in its current content is shown as `(matched in index; no line located)`. Results are labelled `source: keyword`. Tests, docs and generated files are ranked lower than source files by default; `--path` and `--ext` target them when that is what you want. Results are candidate files to check, not answers.

```bash
# Basic discovery
cs search "authentication middleware"

# Only show results under a path
cs search "database connection" --path ./pkg/db

# Filter by file extensions
cs search "error handling" --ext .go,.ts

# Limit number of files
cs search "retry logic" --limit 5
```

`--path` and `--ext` filter the ranked results; they never narrow what is indexed. Exit status is 1 when nothing matches, or when the working tree cannot be read completely (the error is printed; old results are never returned). Known limit: an edit that keeps a file's size and modification time and adds new terms is found only after `cs index --force`.

### `cs status [path]`

Show the index file, file count, skipped count, size and last refresh of this worktree, and the indexes of other worktrees under the state directory (orphans are flagged, with a pointer to `cs clear --orphans`). It never creates an index.

```bash
cs status
```

### `cs index [path]`

Optional warm-up: build or refresh the keyword index and print what the refresh did. `cs search` does this by itself.

```bash
# Build or refresh the index of the current worktree
cs index

# Hash every file, not only those whose size or modification time changed
cs index --force
```

The `--branch` and `--commit` flags were removed; the index records neither.

### `cs clear [path]`

Delete the local index of this worktree only. It never touches other worktrees' indexes or any remote store. It reports and exits 0 if there is no index.

```bash
cs clear
```

`cs clear --orphans` instead removes the indexes of worktrees that no longer exist, and only those: never this worktree's index, no path argument, never combined with the normal clear. `--dry-run` (only with `--orphans`) lists candidates and deletes nothing; indexes that are busy or unreadable are skipped only by the real run. Nothing is removed automatically.

```bash
cs clear --orphans --dry-run
cs clear --orphans
```

### `cs extract -f <file-or-dir> -s <symbol>`

Extract a named symbol using tree-sitter AST parsing.

```bash
cs extract -f ./pkg/lsp/refs.go -s NormalizeRefKind
cs extract -f ./pkg/lsp/refs.go -s NormalizeRefKind --format json
```

### `cs check <path> [path...]`

Check one or more files or a small directory for LSP-reported syntax errors. Requires LSP. Directories with more than 50 matching files are rejected — pass individual files instead.

```bash
cs check ./cmd/cs/check_command.go
cs check ./cmd/cs/check_command.go ./pkg/lsp/check.go
cs check ./cmd/cs
```

### `cs refs <symbol>`

Find references for a symbol. Falls back to grep if LSP is unavailable.

```bash
cs refs NormalizeRefKind
cs refs NormalizeRefKind --path ./pkg/lsp
cs refs NormalizeRefKind --kind function
```

### `cs callers <symbol>`

Trace incoming callers for a symbol. Requires LSP.

```bash
cs callers runSearch
cs callers runSearch --path ./cmd/cs --depth 2
```

### `cs implements <symbol>`

Find implementations of a type or interface. Requires LSP.

```bash
cs implements Store
cs implements Store --path ./pkg
```

### `cs init [path]`

Create `.codesight/config.toml` and `.codesight/.gitignore` for a repo.

```bash
cs init /path/to/repo
```

### `cs config [path]`

Show effective CodeSight configuration values and their provenance.

```bash
cs config /path/to/repo
```

### `cs lsp ...`

Manage warmed LSP daemons directly.

```bash
cs lsp warmup /path/to/repo
cs lsp status /path/to/repo
cs lsp restart /path/to/repo
cs lsp cleanup
```

## Supported Languages

**AST-aware chunking**:
- Go, TypeScript, JavaScript, Python, Java, Rust, C, C++

**Symbol extraction**:
- Go, TypeScript, JavaScript, Python, Java, Rust, C++, XML, HTML

**LSP navigation**:
- Go, Python, Java, TypeScript/JavaScript, Rust, C/C++

## Examples

```bash
# Unified retrieval — start here for any code investigation
cs Authenticate
cs Authenticate --depth 2 --budget large
cs "connection refused"

# Search for authentication logic
cs status
cs index
cs search "JWT token validation and refresh"

# Find database migrations in Python files
cs search "database schema migration" --ext .py

# Look for error handling in Go code
cs search "error wrapping and context" --ext .go --limit 20

# Extract one symbol instead of reading the whole file
cs extract -f ./pkg/lsp/refs.go -s NormalizeRefKind

# Fast syntax-error feedback
cs check ./cmd/cs/main.go

# Inspect effective config
cs config .

# Check daemon status for LSP-backed commands
cs lsp status .
```
