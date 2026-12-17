# PRD: Local Keyword Index (replacing Milvus)

## Problem

Semantic search (`cs index`, `cs search`, and the semantic step of `cs <query>`) depends on a running Milvus server and Ollama. In practice the feature is not usable:

1. **It costs resources.** A Milvus container must run permanently for a feature that is used occasionally.

2. **The index is almost always outdated.** The current design makes this unavoidable:
   - The collection is named after the directory path and tagged with one commit SHA (`pkg/version.go`). A new commit or a branch switch makes the whole index stale; every worktree is a separate path with its own index.
   - The only refresh is a full rebuild: `cs index` drops the collection and re-embeds every chunk (`pkg/indexer.go`). A failure in between leaves no usable index.
   - Staleness is judged by commit SHA, so uncommitted edits are never reflected until a manual re-index.
   - `cs search` does not check freshness at all. It only checks that a collection exists and silently returns results from whatever state was indexed last.

3. **Every unified query pays for it.** `cs <query>` tries to connect to Milvus before routing (`cmd/cs/query_command.go`, 2s timeout), although the semantic step only runs after a text miss. With Milvus down, a symbol lookup takes about 2.2s instead of about 0.03s.

4. **Search is dense-only.** There is no keyword leg and no rank fusion. Recent research on repository-level code search finds that a fair BM25 baseline over whole files closes most of the gap to dense embeddings, and that fusing both beats either alone (arXiv:2611.20455). The current design gets neither benefit.

Swapping Milvus for an embedded vector store would remove the server but keep problems 2 and 4. The index design has to change, not only the storage.

## Goal

A search index that:

- needs no server and no Ollama for the default search,
- is reconciled with the working tree on every search, so branch switches, worktrees and uncommitted edits need no manual step,
- costs a full build once per worktree and afterwards only the changed files,
- reports clearly when it cannot give a complete answer, instead of returning old results.

## Non-Goals

- Shared or multi-user index
- File watcher or background daemon
- MCP server
- Vector search in phase 1 (see Phase 2)
- New graph or call-flow features

## Design

### Storage

One SQLite file per worktree, kept outside the repository:

```
${CODESIGHT_STATE_DIR:-~/.codesight}/index/<hash of canonical absolute worktree root>/index.db
```

The index is not placed in `.codesight/` inside the project: `cs init` only ignores `lsp/` there, a first search may run without `cs init`, and a file in the tree would appear as untracked changes or fail on read-only checkouts.

Schema:

| Table | Content |
|---|---|
| `files` | `rowid`, relative `path` (unique), `size`, `mtime_ns`, `content_hash` |
| FTS5 table (same `rowid`) | `path`, `body`, `identifiers` |
| `meta` | index format version, tokenizer version |

- Paths are stored relative to the worktree root.
- `identifiers` holds identifiers split into words on camelCase and snake_case boundaries (`startDueDiligenceProcess` → `start due diligence process`), so natural-language queries match code names.
- No commit SHA and no branch name are stored. Freshness is defined by file content alone, so branch, worktree and dirty state need no special handling.
- A change of the format or tokenizer version triggers a rebuild.

### Indexed unit: whole files

Each file is one document. Chunks are not indexed in phase 1:

- The existing splitter keeps only selected syntax nodes, so chunk-only indexing would drop imports, comments and top-level code, and would separate terms that belong together.
- The research cited above found whole-file BM25 to be the stronger lexical baseline.

Ranking by best chunk is a possible later experiment, not part of this design.

### Refresh

Every keyword search first reconciles the index with the working tree, in one transaction:

1. Walk the tree with the existing `pkg/ignore` matcher.
2. Compare `size` and `mtime_ns` with the `files` table.
3. Re-hash files that differ; re-index those whose hash changed.
4. Remove rows for files that no longer exist or are now ignored.

Rules:

- The first search in a worktree builds the index. No `cs index` call is required.
- Commands that do not use the index (`extract`, `list`, symbol queries, LSP commands) do no refresh work.
- There is no time-based cache. The walk runs on every keyword search.
- Ignore-rule changes are handled by the normal scan (newly ignored files are removed, newly included files are added); no rebuild is needed.
- `--path` and `--ext` filter results before the limit is applied. They never narrow the scan, because a narrowed scan would delete everything outside its scope.
- Files in the result list are re-hashed before display. On a mismatch the file's row is invalidated first, so the retry re-indexes it (a normal stat pass would skip it again), and the search is retried once.
- Known limit: this check only sees files that the query selects. An edit that keeps size and modification time and introduces new terms is not found by a search for those new terms, because the stale row is never a candidate. This is rare (it needs a restored timestamp and an unchanged size) but silent. `cs index --force` hashes every file and recovers from it. If strict freshness is required, hashing all eligible files on every search is the alternative; its cost is part of the acceptance measurements.
- Unseen paths are only deleted after a complete scan of regular files. If the scan is incomplete, the search fails with a clear error; it does not fall back to old results. This requires tightening `pkg/walker.go`, which today skips walk errors silently and admits symlinked files.
- Refresh and query on the same index file are serialized with a bounded wait, so two `cs` processes in the same worktree do not corrupt or duplicate work.

The index is fresh with respect to the file system at scan time. It cannot guarantee a consistent snapshot while a checkout is writing files concurrently; the re-hash of returned files limits the effect of that.

### Search

- Ranking: BM25 over files, with `path` and `identifiers` weighted above `body`.
- The query is split with the same identifier rules as the index; the original terms are kept as well. Literal terms are quoted for the FTS5 `MATCH` expression so punctuation cannot break the query.
- Ties are broken by path for deterministic output.

### Output

For the top files, `cs` reads the current file content, selects the matching lines, and resolves the enclosing symbol on demand with the existing tree-sitter extractor where the language is supported.

Each result shows:

- file and line range,
- symbol name and kind, where known,
- the matched lines,
- the source label `keyword`.

A hit on the path alone is shown as such, without a snippet.

### Commands

| Command | Behavior |
|---|---|
| `cs search <query>` | Keyword search with automatic refresh |
| `cs <query>` (text intent) | Uses the keyword index after a literal text miss; replaces the Milvus connect |
| `cs index` | Optional warm-up: builds or refreshes the index. `--force` runs the full rescan |
| `cs status` | Reports index file location, file count, size, last refresh |
| `cs clear` | Deletes the local index file only |

Flags that lose their meaning are removed, not kept as no-ops: `cs index --branch` and `cs index --commit` are deleted, since the index no longer records a branch or commit. Using them fails with the standard unknown-flag error. The README and agent templates are updated accordingly.

### SQLite driver

`modernc.org/sqlite` (pure Go, FTS5 included by default), provided FTS5 is verified on all build targets.

`mattn/go-sqlite3` was considered, since cgo is already required for tree-sitter. It needs a build tag for FTS5, so a plain `go test ./...` or `go install` would produce a build without full-text search. Plain Go workflows must keep working.

### Milvus retirement

- Milvus support is removed once the local index passes the acceptance tests below. No second backend is maintained.
- `db.*` configuration keys and `CODESIGHT_DB_*` variables produce a warning only when explicitly set; defaults are removed from `cs init` output.
- `cs clear` never drops remote collections after the change.
- The change in search semantics (keyword instead of dense) is documented in the README and the agent templates.
- Removes `milvus-sdk-go` and its transitive gRPC/protobuf dependencies.

## Tests

Tests are written before the behavior (`pkg/vectorstore` has no tests today, and the new store replaces it).

- Edit a file: new content is found, old content is not.
- Delete and rename a file.
- Branch switch simulation: many files change at once.
- Two worktrees of the same repository, used alternately.
- Uncommitted edit is found.
- Edit with preserved size and modification time is caught on display when the stale file is selected; the retry returns the new content.
- The same edit searched by a new term only is missed until `cs index --force` (documents the known limit).
- Ignore-rule change adds and removes files.
- `--path` and `--ext` searches do not shrink the index.
- Two competing first searches on the same worktree.
- Failed or incomplete scan fails visibly and keeps the index intact.
- Path-only hit shows no snippet.
- Queries with punctuation and code identifiers.
- Unchanged tree: refresh re-indexes nothing.

## Acceptance Measurements

Measured on a large real codebase (250K LOC Java) before Milvus is removed:

| Measurement | Purpose |
|---|---|
| Cold build time | Cost of the first search in a new worktree |
| Warm search, median and 95th percentile | Cost of the walk on every search |
| Search after one edited file | Incremental cost |
| Search after a branch switch | Cost of the main use case |
| Index file size | Disk cost per worktree |
| Warm search with all files hashed | Cost of strict freshness, to decide whether the stat shortcut is needed |

The walk touches every eligible file on each search. If warm search latency is not acceptable on large trees, the refresh strategy has to be revisited before release.

## Phases

### Phase 0: Output and latency fixes (independent of the index)

- Connect to the search backend lazily, only when the semantic or keyword step runs.
- Report misses and unavailable services explicitly; a path or text query that finds nothing must not print an empty symbol result with a success status.
- Path queries return the `cs list` outline of the file.
- An unresolved symbol with text hits is reported as "no definition, text matches only".
- Remove the "direct call" label derived from a parenthesis in the line, and hide ranking scores by default; keep snippets and source.
- Correct the agent templates that instruct agents to trust `cs` output without verification.

### Phase 1: Local keyword index

Storage, refresh, search, output and commands as described above, including tests and acceptance measurements.

### Phase 1b: Milvus removal

After Phase 1 passes acceptance.

### Phase 2: Vectors (deferred, conditional)

No vector tables or vector code are added in Phase 1. Vectors are revisited only if real tasks show misses that keyword search cannot recover. If pursued:

- An embedding cache shared across worktrees, keyed by a hash of the exact embedding input plus model identity and version. A branch switch then embeds only content that was never seen; switching back costs nothing.
- Results fused with keyword results by rank; fusion is only added if vectors recover misses that matter.
- Ollama stays optional and is never required for the default search. A query still needs one embedding call, so vector search is opt-in.

## Risks

| Risk | Mitigation |
|---|---|
| Walk on every search is too slow on very large trees | Acceptance measurements before release; revisit refresh strategy if needed |
| Keyword search misses conceptual queries with no shared vocabulary | Identifier splitting; Phase 2 remains available if measured misses justify it |
| Existing users rely on Milvus-backed search | Warning on explicitly set config; documented change; no remote data is dropped |
| Pure-Go SQLite driver lacks FTS5 on a target or is too slow | Verify on all build targets in Phase 1; cgo driver with build tag is the fallback |
| Index files accumulate for deleted worktrees | `cs status` lists them; `cs clear` removes one; cleanup of orphans can follow the existing `cs lsp cleanup` pattern |

## Open Questions

- Is the benefit over native grep and file reads large enough to justify the upkeep? A replay of real tasks (Java and Go; exact, flow and conceptual queries; same model and comparable instructions) with and without `cs` should answer this. Correct outcomes are scored first, then tokens and elapsed time.