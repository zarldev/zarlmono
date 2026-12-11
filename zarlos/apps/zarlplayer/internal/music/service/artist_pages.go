package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

type artistAlbumPageAccess = music.ArtistAlbumPager

const artistPageOperationBudget = 40 * time.Second

func copyAlbumPage(p music.AlbumPage) music.AlbumPage {
	p.Albums = copyArtistItems(p.Albums)
	if p.RetrievedFrom == "" {
		p.RetrievedFrom = music.Local
	}
	return p
}

func freshArtistPage(at time.Time) bool {
	return !at.IsZero() && !at.After(time.Now().Add(time.Minute)) && time.Since(at) < 24*time.Hour
}

const artistReleasesScope = "artist-releases-v1"
const legacyArtistFallbackScope = "legacy-artist-releases-fallback"

var errLegacyArtistPage = errors.New("cached artist releases require refresh")

func artistOwnAlbums(items []music.SavedItem, artist string) []music.SavedItem {
	own := make([]music.SavedItem, 0, len(items))
	for _, item := range items {
		for _, id := range item.ArtistIDs {
			if id == artist {
				own = append(own, item)
				break
			}
		}
	}
	return own
}

func artistFullPage(items []music.SavedItem, artist string, offset int, checked time.Time) music.AlbumPage {
	items = artistOwnAlbums(items, artist)
	start, end := min(offset, len(items)), min(offset+10, len(items))
	p := music.AlbumPage{ArtistURI: artist, Scope: artistReleasesScope, Albums: copyArtistItems(items[start:end]), Offset: offset, NextOffset: offset + 10, CheckedAt: checked}
	if end == len(items) || offset == 990 {
		p.Complete, p.NextOffset = true, -1
	}
	return p
}

func artistCachedPage(p music.AlbumPage, artist string) music.AlbumPage {
	p.Albums = artistOwnAlbums(p.Albums, artist)
	if p.Scope != artistReleasesScope {
		p.Scope, p.Complete, p.NextOffset = legacyArtistFallbackScope, false, -1
	}
	return p
}

func (s *Service) artistReleaseEpoch(ctx context.Context, account, artist string) (time.Time, error) {
	p, found, err := s.store.GetArtistPage(ctx, account, artist, 0)
	if err != nil || !found || p.Scope != artistReleasesScope {
		return time.Time{}, err
	}
	return p.CheckedAt, nil
}

// A caller may have read a miss before another operation committed its page and
// left the flight. Recheck durable state after admission, before touching the API.
func (s *Service) artistPageRequestStillNeeded(ctx context.Context, account, artistURI string, offset int, refresh bool, observed time.Time) (bool, error) {
	if !s.providerIdentity(account) {
		return false, ErrLibraryNotConnected
	}
	page, found, err := s.store.GetArtistPage(ctx, account, artistURI, offset)
	if err != nil {
		if !s.cacheIdentity(account) {
			return false, ErrLibraryNotConnected
		}
		return false, fmt.Errorf("read artist page: %w", err)
	}
	epoch, err := s.artistReleaseEpoch(ctx, account, artistURI)
	if err != nil {
		if !s.cacheIdentity(account) {
			return false, ErrLibraryNotConnected
		}
		return false, fmt.Errorf("read artist page epoch: %w", err)
	}
	if !s.providerIdentity(account) {
		return false, ErrLibraryNotConnected
	}
	if found && page.Scope == artistReleasesScope && !page.CheckedAt.Before(epoch) && freshArtistPage(page.CheckedAt) && (!refresh || page.CheckedAt.After(observed)) {
		return false, nil
	}
	return true, nil
}

func (s *Service) cacheIdentity(account string) bool {
	s.mu.Lock()
	same := account != "" && !s.closed && s.account == account
	s.mu.Unlock()
	state := s.engine.Snapshot()
	return same && (state.Account == "" || state.Account == account)
}

func (s *Service) providerIdentity(account string) bool {
	return s.cacheIdentity(account) && func() bool {
		state := s.engine.Snapshot()
		return state.Ready && state.Account == account
	}()
}

// ArtistAlbumPage reads one durable page or fetches exactly the requested offset.
// Failed refreshes return any previously verified page together with the error.
func (s *Service) resolveArtistAlbumPage(caller context.Context, artistURI string, offset int, refresh bool) (music.AlbumPage, error) {
	if !validArtistURI(artistURI) || offset < 0 || offset > 990 || offset%10 != 0 {
		return music.AlbumPage{}, music.ErrLibraryAuthorizationConfig
	}
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return music.AlbumPage{}, err
	}
	defer release()
	s.mu.Lock()
	account, access := s.account, s.libraryAPI
	s.mu.Unlock()
	result, resultErr := s.resolveArtistAlbumPageForAccount(ctx, account, access, artistURI, offset, refresh)
	if !s.cacheIdentity(account) {
		return music.AlbumPage{}, ErrLibraryNotConnected
	}
	return result, resultErr
}

func (s *Service) resolveArtistAlbumPageForAccount(ctx context.Context, account string, access music.LibraryProvider, artistURI string, offset int, refresh bool) (music.AlbumPage, error) {
	if account == "" {
		return music.AlbumPage{}, ErrLibraryNotConnected
	}
	if !s.cacheIdentity(account) {
		return music.AlbumPage{}, ErrLibraryNotConnected
	}
	// Compare verified complete and paged snapshots by check time.
	full, checked, hasFull, err := s.store.ArtistCatalog(ctx, account, artistURI)
	if err != nil {
		return music.AlbumPage{}, fmt.Errorf("read artist catalog: %w", err)
	}
	var cached music.AlbumPage
	found := false
	if hasFull {
		cached = artistFullPage(full, artistURI, offset, checked)
		found = true
	}
	page, pageFound, err := s.store.GetArtistPage(ctx, account, artistURI, offset)
	if err != nil {
		if !s.cacheIdentity(account) {
			return music.AlbumPage{}, ErrLibraryNotConnected
		}
		return music.AlbumPage{}, fmt.Errorf("read artist page: %w", err)
	}
	if pageFound && (!found || page.CheckedAt.After(cached.CheckedAt)) {
		cached, found = artistCachedPage(page, artistURI), true
	}
	// A successful page-zero refresh invalidates older full catalogs and other
	// offsets for fresh reads, without discarding them as error fallbacks.
	epoch, err := s.artistReleaseEpoch(ctx, account, artistURI)
	if err != nil {
		if !s.cacheIdentity(account) {
			return music.AlbumPage{}, ErrLibraryNotConnected
		}
		return music.AlbumPage{}, fmt.Errorf("read artist page epoch: %w", err)
	}
	eligible := found && cached.Scope == artistReleasesScope && !cached.CheckedAt.Before(epoch)
	if !eligible {
		if pageFound && page.Scope == artistReleasesScope && !page.CheckedAt.Before(epoch) {
			cached, eligible = artistCachedPage(page, artistURI), true
		} else if hasFull && !checked.Before(epoch) {
			cached, eligible = artistFullPage(full, artistURI, offset, checked), true
		}
	}
	if eligible && freshArtistPage(cached.CheckedAt) && !refresh {
		return copyAlbumPage(cached), nil
	}
	if !s.providerIdentity(account) {
		if !s.cacheIdentity(account) {
			return music.AlbumPage{}, ErrLibraryNotConnected
		}
		if eligible && found {
			return copyAlbumPage(cached), nil
		}
		if found && cached.Scope == legacyArtistFallbackScope {
			return copyAlbumPage(cached), errLegacyArtistPage
		}
		return copyAlbumPage(cached), ErrLibraryNotConnected
	}
	provider, ok := access.(artistAlbumPageAccess)
	if !ok {
		return copyAlbumPage(cached), ErrSavedLibraryUnavailable
	}
	key := account + "|artist-page|" + artistURI + "|" + strconv.Itoa(offset)
	var fetched atomic.Bool // Only this caller's admitted operation can claim its provider fetch.
	lease, err := s.operations.Acquire(ctx, key, operations.Policy{Budget: artistPageOperationBudget}, false, func(jobCtx context.Context) error {
		return s.fetchArtistAlbumPage(jobCtx, provider, account, artistURI, offset, refresh, cached.CheckedAt, &fetched)
	})
	if err != nil {
		return copyAlbumPage(cached), err
	}
	defer lease.Release()
	if err = lease.Wait(ctx); err != nil {
		return copyAlbumPage(cached), err
	}
	if !s.cacheIdentity(account) {
		return music.AlbumPage{}, ErrLibraryNotConnected
	}
	page, present, err := s.store.GetArtistPage(ctx, account, artistURI, offset)
	if err != nil {
		return copyAlbumPage(cached), err
	}
	if !present {
		return copyAlbumPage(cached), library.ErrNotFound
	}
	resolved := copyAlbumPage(artistCachedPage(page, artistURI))
	resolved.RetrievedFrom = music.Local
	if fetched.Load() {
		resolved.RetrievedFrom = music.Provider
	}
	return resolved, nil
}
