package engine

import (
	"context"
	"sync"
)

// LazySearchProvider defers building its backing SearchProvider until the
// first Search call, so queries that resolve without the keyword step never
// touch the search index.
type LazySearchProvider struct {
	// Open builds the provider and returns it together with a function that
	// releases it. The release function may be nil.
	Open func(ctx context.Context) (SearchProvider, func(), error)

	once     sync.Once
	provider SearchProvider
	release  func()
	openErr  error
}

// Search opens the backing provider on first use and delegates to it. An open
// failure is cached and returned on every call.
func (l *LazySearchProvider) Search(ctx context.Context, workspaceRoot, query string, limit int) ([]SymReference, error) {
	l.once.Do(func() {
		l.provider, l.release, l.openErr = l.Open(ctx)
	})
	if l.openErr != nil {
		return nil, l.openErr
	}
	return l.provider.Search(ctx, workspaceRoot, query, limit)
}

// Close releases the backing provider if it was opened.
func (l *LazySearchProvider) Close() {
	if l.release != nil {
		l.release()
	}
}
