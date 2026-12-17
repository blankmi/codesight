---
name: cs
description: >-
  Code intelligence CLI that finds definitions, references, callers,
  implementations and keyword-ranked candidate files in a codebase. Use when the
  user asks where something is defined or used, who calls a function, how a
  feature works, or which files deal with a topic, before reaching for grep or
  file reads.
---

# CodeSight (`cs`)

## Retrieval policy

Use `cs` as the FIRST tool for any code question. Do not use `rg`, `grep`, `find`, or `cat` for initial discovery.

`cs` already controls its own output size. Run it directly — never pipe through `head`, `tail`, or `grep`.

## Default: use `cs <symbol>`

**Always start with `cs <symbol>`** — it finds the file, extracts the definition, and returns refs, plus callers when a language server is available, in one call. You do NOT need to know the file path. If no callers are shown, that is not evidence the symbol is unused: without a language server `cs` reports no callers; check the refs instead.

```bash
cs storeSupplierDeleteList    # finds file, shows definition + refs (+ callers with LSP)
cs StartPageViewBean          # same — no file path needed
```

## Specialized subcommands (only when needed)

| Need | Command |
|---|---|
| Interface/abstract implementations | `cs implements <type>` |
| All references to a symbol | `cs refs <symbol>` |
| Caller chain (who calls X) | `cs callers <symbol> --depth 2` |
| Re-extract from a KNOWN file path | `cs extract -f <file> -s <symbol>` |
| Conceptual / architectural question | `cs search "<question>"` |
| Need more context on a symbol | `cs <symbol> --depth 2 --budget large` |
| Fast syntax-error feedback for one or more files | `cs check <path> [path...]` |

Do NOT use `cs extract` unless you already have the file path from a previous cs call. Use `cs <symbol>` instead.

For full command reference, read [references/reference.md](references/reference.md).

## STOP AFTER EACH CALL

cs output is budgeted. After each call:

1. READ the result, and note what each part guarantees:
   - Definitions and `cs list` outlines are tree-sitter syntactic matches. An outline lists top-level or selected declarations, not every nested one, and with several same-named definitions `cs` cannot tell which one you mean: verify when the result is ambiguous.
   - References with `source: grep` are text matches, not semantic references; `source: lsp` references are semantic when the language server is available; `source: keyword` results are files ranked by the words of the query (matched lines, or `path match`), not definitions or references; they are candidate files to check, not answers, and tests, docs and generated files are ranked lower by default (`--path` or `--ext` target them).
   - Exit status 1 (`No Matches`, `Path Not Found`, `No Exact Symbol`, no outline) means nothing was found; an `unavailable` search step means it was not fully searched. Verify with `rg` or a file read before concluding something does not exist. `No Definition` exits 0 and means the definition lookup failed and only fallback matches are shown (the `source:` label says whether they are grep text matches or keyword-ranked files): verify them.
2. ANSWER the question if the result is sufficient. Do NOT make another cs call.
3. Only make a follow-up call if the result says `not_found` or `ambiguous`, or you need a DIFFERENT symbol.

**Maximum 3 cs calls per question.** If 3 calls haven't answered the question, switch to `rg` or file reads.

Do NOT:
- Use `cs extract` without a known file path — use `cs <symbol>` instead
- Chain `cs query → cs query` for the same or related symbols
- Pipe cs output through `head` or `tail`

## Key flags

- `--depth <n>` — caller expansion depth (default 1)
- `--budget auto|small|medium|large` — output size target
- `--path <dir>` — scope to a subdirectory
- `--mode auto|symbol|text|ast|path` — override query classification
- `cs search` only: `--path <dir>` and `--ext .go,.ts` filter the ranked results; they never narrow what is indexed. No service is needed: the index is a local file refreshed on every search

## Fallback

Use `rg` or file reads ONLY when:
- cs returns `not_found` or `ambiguous`
- cs exits 1, labels the result as fallback matches only (`No Definition`), or reports an unavailable step
- cs output explicitly says to use shell tools
- You need non-code files (configs, logs, docs)
