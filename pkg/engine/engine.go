package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"codesight/pkg/keyword"
)

// RefsProvider fetches structured references for a symbol.
type RefsProvider interface {
	FindRefs(ctx context.Context, workspaceRoot, filterPath, symbol, kind string) ([]SymReference, string, error)
}

// CallersProvider fetches structured callers for a symbol.
type CallersProvider interface {
	FindCallers(ctx context.Context, workspaceRoot, filterPath, symbol string, depth int) ([]SymCaller, error)
}

// ImplProvider fetches structured implementations for a symbol.
type ImplProvider interface {
	FindImplementations(ctx context.Context, workspaceRoot, filterPath, symbol string) ([]SymImpl, error)
}

// ExtractProvider resolves a symbol definition.
type ExtractProvider interface {
	Extract(workspaceRoot, symbol string) ([]*SymDefinition, error)
}

// ListProvider produces the symbol outline of a file, or the per-file symbol
// summary of a directory, as `cs list` does.
type ListProvider interface {
	List(path string, directory bool) (output string, warnings []string, err error)
}

// SearchProvider ranks files of the workspace for a free-text query, with the
// matched lines of each file. A file that matched on its path alone is returned
// as one reference with PathOnly set. The limit counts files.
type SearchProvider interface {
	Search(ctx context.Context, workspaceRoot, query string, limit int) ([]SymReference, error)
}

// Engine orchestrates a unified query across extract, refs, callers, and implements.
type Engine struct {
	WorkspaceRoot string
	Refs          RefsProvider
	Callers       CallersProvider
	Implements    ImplProvider
	Extractor     ExtractProvider
	Lister        ListProvider
	Search        SearchProvider
}

// QueryOptions configures a single unified query.
type QueryOptions struct {
	Query  string
	Path   string // --path scope
	Depth  int    // --depth
	Budget string // auto|small|medium|large
	Mode   string // auto|symbol|text|ast|path
}

// Query performs a unified retrieval, routing internally based on query classification.
func (e *Engine) Query(ctx context.Context, opts QueryOptions) (*SymbolIntelligence, error) {
	intent := Classify(opts.Query, opts.Mode)
	budget := ComputeBudget(opts.Budget, opts.Depth)
	depth := opts.Depth
	if depth <= 0 {
		depth = 1
	}

	filterPath := opts.Path

	result := &SymbolIntelligence{
		Query: opts.Query,
		Mode:  string(intent),
		Meta: SymMeta{
			Mode:        string(intent),
			SearchChain: []string{string(intent)},
			Budget:      budget,
		},
	}

	switch intent {
	case IntentSymbol:
		e.querySymbol(ctx, result, filterPath, depth, budget)
	case IntentPath:
		e.queryPath(result)
	case IntentText:
		e.queryText(ctx, result, filterPath, budget)
		if result.Status == "" {
			result.Status = "not_found"
			result.Meta.NextHint = "no matches; text search is a literal substring match, so try an identifier or a shorter phrase"
		}
	case IntentAST:
		result.Status = "not_found"
		result.Meta.NextHint = "AST search is not yet implemented; try --mode symbol or --mode text"
	}

	return result, nil
}

func (e *Engine) querySymbol(ctx context.Context, result *SymbolIntelligence, filterPath string, depth int, budget SymBudget) {
	symbol := result.Query
	result.Symbol = symbol

	// Step 1: Extract definition.
	var def *SymDefinition
	var allDefs []*SymDefinition
	if e.Extractor != nil {
		defs, err := e.Extractor.Extract(e.WorkspaceRoot, symbol)
		if err == nil && len(defs) > 0 {
			allDefs = defs
			def = defs[0]
		}
	}

	if def == nil {
		// Degrade: symbol not found, try text fallback.
		result.Meta.SearchChain = append(result.Meta.SearchChain, "text")
		e.queryText(ctx, result, filterPath, budget)
		switch result.Status {
		case "":
			result.Status = "not_found_exact"
			result.Meta.NextHint = "retry with --path, or provide a fuller query"
		case "ok":
			// Matches exist but no definition does.
			result.Status = "no_definition"
			result.Meta.NextHint = "no definition found; verify these matches before relying on them"
		}
		return
	}

	result.Status = "ok"
	result.Meta.Confidence = 0.85

	// Apply slicing if definition exceeds budget.
	if def.Body != "" {
		bodyLines := strings.Count(def.Body, "\n") + 1
		if bodyLines > budget.DefinitionLines {
			source, err := os.ReadFile(def.File)
			if err == nil {
				if IsClassLikeType(def.Type) && !isFailureCueQuery(result.Query) {
					sig, outline, topMethods, strategy := OutlineClassDefinition(
						source, def.Language, symbol, def.Line, def.EndLine, budget.DefinitionLines)
					if strategy == "signature_plus_outline" {
						def.Signature = sig
						def.Outline = outline
						def.Slices = topMethods
						def.ViewStrategy = strategy
						def.Body = ""
					} else {
						// OutlineClassDefinition returned "" (AST failure); fall back to slices.
						sig, slices, strategy := SliceDefinition(source, def.Language, def.Line, def.EndLine, budget.DefinitionLines)
						def.Signature = sig
						def.Slices = slices
						def.ViewStrategy = strategy
						if strategy == "signature_plus_slices" {
							def.Body = ""
						}
					}
				} else {
					sig, slices, strategy := SliceDefinition(source, def.Language, def.Line, def.EndLine, budget.DefinitionLines)
					def.Signature = sig
					def.Slices = slices
					def.ViewStrategy = strategy
					if strategy == "signature_plus_slices" {
						def.Body = ""
					}
				}
			}
		} else {
			def.ViewStrategy = "full_body"
		}
	}
	result.Definition = def
	if len(allDefs) > 1 {
		result.OtherDefinitions = make([]SymDefinitionRef, 0, len(allDefs)-1)
		for _, other := range allDefs[1:] {
			if other == nil {
				continue
			}
			result.OtherDefinitions = append(result.OtherDefinitions, SymDefinitionRef{
				File:    other.File,
				Line:    other.Line,
				EndLine: other.EndLine,
				Type:    other.Type,
			})
		}
	}

	// Step 2: Parallel fetch of refs, callers, implements.
	type refsResult struct {
		refs   []SymReference
		source string
		err    error
	}
	type callersResult struct {
		callers []SymCaller
		err     error
	}
	type implResult struct {
		impls []SymImpl
		err   error
	}

	var wg sync.WaitGroup
	var rr refsResult
	var cr callersResult
	var ir implResult

	if e.Refs != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rr.refs, rr.source, rr.err = e.Refs.FindRefs(ctx, e.WorkspaceRoot, filterPath, symbol, "")
		}()
	}

	if e.Callers != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cr.callers, cr.err = e.Callers.FindCallers(ctx, e.WorkspaceRoot, filterPath, symbol, depth)
		}()
	}

	if e.Implements != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ir.impls, ir.err = e.Implements.FindImplementations(ctx, e.WorkspaceRoot, filterPath, symbol)
		}()
	}

	wg.Wait()

	defFile := ""
	if def != nil {
		defFile = def.File
	}

	// Process refs.
	if rr.err != nil {
		result.Meta.Errors = append(result.Meta.Errors, "refs: "+rr.err.Error())
	} else {
		maxRefItems := budget.ReferenceLines / 2 // ~2 lines per ref entry
		if maxRefItems < 1 {
			maxRefItems = 1
		}
		result.Meta.RefsTotal = len(rr.refs)
		result.References = ScoreReferences(rr.refs, defFile, maxRefItems)
		result.Meta.RefsShown = len(result.References)
		result.Meta.RefsSource = rr.source
	}

	// Process callers.
	if cr.err != nil {
		result.Meta.Errors = append(result.Meta.Errors, "callers: "+cr.err.Error())
	} else {
		maxCallerItems := budget.CallerLines / 2
		if maxCallerItems < 1 {
			maxCallerItems = 1
		}
		result.Callers = ScoreCallers(cr.callers, defFile, maxCallerItems)
	}

	// Process implements.
	if ir.err != nil {
		result.Meta.Errors = append(result.Meta.Errors, "implements: "+ir.err.Error())
	} else {
		result.Implementations = ir.impls
	}
}

func (e *Engine) queryPath(result *SymbolIntelligence) {
	query := result.Query

	info, err := os.Stat(query)
	if err != nil {
		result.Status = "not_found"
		result.Meta.NextHint = "file or directory not found: " + query
		return
	}

	if e.Lister == nil {
		result.Status = "outline_unavailable"
		result.Meta.NextHint = "no outline provider configured; read the file directly"
		return
	}

	output, warnings, err := e.Lister.List(query, info.IsDir())
	if err != nil {
		result.Status = "outline_unavailable"
		result.Meta.Errors = append(result.Meta.Errors, "outline: "+err.Error())
		result.Meta.NextHint = "no symbol outline for this path; read the file directly"
		return
	}

	result.Status = "ok"
	result.PathOutline = output
	for _, warning := range warnings {
		result.Meta.Errors = append(result.Meta.Errors, "outline: "+warning)
	}
}

func (e *Engine) queryText(ctx context.Context, result *SymbolIntelligence, filterPath string, budget SymBudget) {
	maxItems := budget.ReferenceLines / 2
	if maxItems < 1 {
		maxItems = 1
	}

	// Step 1: grep-based text search via refs provider.
	result.Meta.TextSearch = "not attempted: no text search provider configured"
	if e.Refs != nil {
		refs, source, err := e.Refs.FindRefs(ctx, e.WorkspaceRoot, filterPath, result.Query, "")
		if err != nil {
			result.Meta.Errors = append(result.Meta.Errors, "text search: "+err.Error())
			result.Meta.TextSearch = "unavailable: " + err.Error()
		} else if len(refs) == 0 {
			result.Meta.TextSearch = "no matches"
		} else {
			result.Status = "ok"
			result.Meta.Confidence = 0.50
			result.Meta.TextSearch = fmt.Sprintf("%d matches", len(refs))
			result.Meta.KeywordSearch = "not attempted: text search found matches"
			result.Meta.RefsTotal = len(refs)
			// Text matches have no definition to anchor proximity scoring on.
			result.References = ScoreReferences(refs, "", maxItems)
			result.Meta.RefsShown = len(result.References)
			result.Meta.RefsSource = source

			for _, ref := range result.References {
				result.Ambiguous = append(result.Ambiguous, SymCandidate{
					Name:   result.Query,
					Type:   "text match",
					File:   ref.File,
					Reason: "text search",
				})
			}
			return
		}
	}

	// Step 2: keyword search over the local index when grep found nothing.
	if e.Search == nil {
		result.Meta.KeywordSearch = "not attempted: no keyword search provider configured"
		return
	}
	result.Meta.SearchChain = append(result.Meta.SearchChain, "keyword")

	limit := maxItems
	if limit < 3 {
		limit = 3
	}

	refs, err := e.Search.Search(ctx, e.WorkspaceRoot, result.Query, limit)
	if err != nil {
		if errors.Is(err, keyword.ErrNoSearchableTerms) {
			result.Meta.KeywordSearch = "not attempted: " + keyword.ErrNoSearchableTerms.Error()
			return
		}
		result.Meta.KeywordSearch = "unavailable: " + err.Error()
		return
	}
	if len(refs) == 0 {
		result.Meta.KeywordSearch = "no results"
		return
	}

	// Results are counted in files: the provider returns one reference per
	// matched line, and several for the same file.
	var files []string
	seen := make(map[string]bool)
	for _, ref := range refs {
		if !seen[ref.File] {
			seen[ref.File] = true
			files = append(files, ref.File)
		}
	}

	result.Status = "ok"
	result.Meta.Confidence = 0.40
	result.Meta.KeywordSearch = fmt.Sprintf("%d %s", len(files), pluralize("file", len(files)))
	result.Meta.RefsTotal = len(files)
	result.Meta.RefsShown = len(files)
	result.References = refs
	result.Meta.RefsSource = "keyword"

	for _, file := range files {
		result.Ambiguous = append(result.Ambiguous, SymCandidate{
			Name:   result.Query,
			Type:   "keyword match",
			File:   file,
			Reason: "keyword search",
		})
	}
}
