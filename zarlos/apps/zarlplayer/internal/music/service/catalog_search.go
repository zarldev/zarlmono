package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

const catalogSearchTTL = time.Minute

// getCatalogSearch keeps explicit provider search separate from durable saved
// membership. Only a bounded in-memory result memo retains catalog hits.
func (s *Service) getCatalogSearch(ctx context.Context, account string, q music.Query) (music.Result, error) {
	text, err := music.ParseCatalogQuery(q.Search, q.Offset)
	if err != nil {
		return music.Result{}, err
	}
	digest := sha256.Sum256([]byte(text))
	memoQuery := q
	memoQuery.Search = hex.EncodeToString(digest[:])
	if cached, found := s.tryResult(account, music.COLLECTION, music.CatalogSearchID, memoQuery); found {
		return cached, nil
	}
	cached, hasCached := s.recallResult(resultKey(account, music.COLLECTION, music.CatalogSearchID, memoQuery))
	if q.Policy == music.LocalOnly {
		if hasCached {
			cached.State.Layer, cached.State.State = music.Memory, music.Stale
			return cached, nil
		}
		return music.Result{}, library.ErrNotFound
	}
	if !s.providerIdentity(account) {
		return music.Result{}, ErrLibraryNotConnected
	}
	s.mu.Lock()
	access := s.libraryAPI
	s.mu.Unlock()
	searcher, ok := access.(music.CatalogSearcher)
	if !ok {
		searcher, ok = s.engine.(music.CatalogSearcher)
	}
	if !ok {
		return music.Result{}, music.ErrLibraryAuthorizationConfig
	}
	key := account + "|catalog-search|" + memoQuery.Search + "|" + strconv.Itoa(q.Offset)
	flight, err := s.flights.Acquire(ctx, key, operations.Policy{Budget: 15 * time.Second}, false, func(jobCtx context.Context) (ResourceOutcome, error) {
		return s.fetchCatalogSearch(jobCtx, searcher, account, text, memoQuery)
	})
	if err != nil {
		return catalogSearchFallback(cached, hasCached, err)
	}
	defer flight.Release()
	if err := flight.Wait(ctx); err != nil {
		return catalogSearchFallback(cached, hasCached, err)
	}
	if err := ctx.Err(); err != nil {
		return music.Result{}, err
	}
	if !s.cacheIdentity(account) {
		return music.Result{}, ErrLibraryNotConnected
	}
	// The completion owns this value even if other requests have since evicted
	// its memo entry. A joined reader never borrows a replacement flight's page.
	now := time.Now()
	return music.Result{Value: flight.Snapshot().Catalog, State: music.ReadState{State: music.Ready, Layer: music.Provider, Parts: music.Metadata, VerifiedAt: now, NextCheck: now.Add(catalogSearchTTL)}}, nil
}

func (s *Service) fetchCatalogSearch(ctx context.Context, searcher music.CatalogSearcher, account, text string, memoQuery music.Query) (ResourceOutcome, error) {
	if !s.providerIdentity(account) {
		return ResourceOutcome{}, ErrLibraryNotConnected
	}
	namespace := s.libraryNamespace() + ":catalog-search"
	if err := s.requestCooldown(ctx, account, namespace, "query"); err != nil {
		return ResourceOutcome{}, err
	}
	page, err := searcher.SearchCatalog(ctx, account, text, memoQuery.Offset)
	if err != nil {
		return ResourceOutcome{}, errors.Join(err, s.recordRequestFailure(account, namespace, "query", err))
	}
	if err := ctx.Err(); err != nil {
		return ResourceOutcome{}, err
	}
	if !s.cacheIdentity(account) {
		return ResourceOutcome{}, ErrLibraryNotConnected
	}
	if err := s.store.ClearRequestState(ctx, account, namespace, "query"); err != nil {
		return ResourceOutcome{}, err
	}
	now := time.Now()
	result := music.Result{Value: music.CloneCatalogPage(page), State: music.ReadState{State: music.Ready, Layer: music.Provider, Parts: music.Metadata, VerifiedAt: now, NextCheck: now.Add(catalogSearchTTL)}}
	s.rememberResult(account, music.COLLECTION, music.CatalogSearchID, memoQuery, result)
	return ResourceOutcome{Catalog: page}, nil
}

func catalogSearchFallback(cached music.Result, found bool, err error) (music.Result, error) {
	if !found || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrLibraryNotConnected) {
		return music.Result{}, err
	}
	cached.State.State, cached.State.Layer = music.Stale, music.Memory
	cached.State.RefreshProblem = RefreshProblem(err, time.Time{})
	return cached, nil
}
