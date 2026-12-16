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

Path queries return the same outline as `cs list`. Each reference list names its source: `lsp` results are semantic, `grep` results are text matches. A query that finds nothing, or a path with no outline, prints a miss report (with the outcome of the text and semantic steps) and exits with status 1. `No Definition` means text matches only; it exits 0 and the matches need verifying.

### `cs search <query>`

Semantic discovery over indexed code.

```bash
# Basic discovery
cs search "authentication middleware"

# Search with path context
cs search "database connection" --path /path/to/repo

# Filter by file extensions
cs search "error handling" --path /path/to/repo --ext .go,.ts

# Limit number of results
cs search "retry logic" --path /path/to/repo --limit 5
```

### `cs status [path]`

Check whether the semantic index exists and whether it is stale.

```bash
cs status /path/to/repo
```

### `cs index <path>`

Build or refresh the semantic index used by `cs search`.

```bash
# Index with explicit metadata
cs index /path/to/repo --branch main --commit abc123

# Index current repo
cs index /path/to/repo

# Force re-index even if up to date
cs index /path/to/repo --force
```

### `cs clear [path]`

Remove the semantic index for a repository. This is destructive.

```bash
cs clear /path/to/repo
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
cs status .
cs index . --branch main --commit "$(git rev-parse HEAD)"
cs search "JWT token validation and refresh" --path .

# Find database migrations in Python files
cs search "database schema migration" --path . --ext .py

# Look for error handling in Go code
cs search "error wrapping and context" --path . --ext .go --limit 20

# Extract one symbol instead of reading the whole file
cs extract -f ./pkg/lsp/refs.go -s NormalizeRefKind

# Fast syntax-error feedback
cs check ./cmd/cs/main.go

# Inspect effective config
cs config .

# Check daemon status for LSP-backed commands
cs lsp status .
```
