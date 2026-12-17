# CodeSight (`cs`) — preferred code reader

Use `cs` for targeted reads before `rg` or file reads. It gives symbol-level
granularity that broad reads cannot.

## Cheatsheet

```bash
cs list --summary -f path/to/package/   # module map: symbols with file, type, LOC
cs list -f path/to/file.go     # symbols in one file + start/end lines, LOC
cs MyFunction                  # definition + refs (+ callers with LSP)
cs search "auth middleware"    # conceptual lookup: files ranked by keyword
cs implements MyInterface      # find implementations
cs callers MyFunc --depth 2    # caller chain
cs refs MySymbol               # all references
cs check path/to/file.go       # syntax check
```

## Workflow

1. `cs list --summary -f <dir>` — structure + file sizes
2. `cs list -f path/to/file.go` — symbols in one file
3. `cs <symbol>` — drill into a specific symbol
4. Read the file directly only when you need implementation detail

## Rules

- Know what each part of a result guarantees. Definitions and `cs list` outlines are tree-sitter syntactic matches: an outline lists top-level or selected declarations, not every nested one, and when several definitions share a name `cs` cannot tell which one you mean. References with `source: grep` are text matches, not semantic references. References with `source: lsp` are semantic when the language server is available. Results with `source: keyword` are files ranked by the words of the query (matched lines, or `path match`), not definitions or references; they are candidate files to check, not answers, and tests, docs and generated files are ranked lower by default (`--path` or `--ext` target them).
- Exit status 1 means nothing was found, or the path has no outline. Exit 0 with `No Definition` means the definition lookup failed and only fallback matches are shown; the `source:` label says whether they are grep text matches or keyword-ranked files. Verify with `rg` or a file read before relying on those matches, an ambiguous result, or an unavailable step.
- Do not re-read a definition `cs` already printed; never run the same command twice.
- Stop after 2–3 `cs` calls; if you still need more, read the file.
- Follow `next_hint` in cs Meta for follow-up context.
- Fall back to `rg` / file reads when `cs` returns `not_found`, `ambiguous`, exits 1, or for non-code files.
