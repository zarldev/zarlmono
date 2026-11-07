package service

import (
	"context"
	"errors"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

// SavedCollections reads independently cached native artist and album memberships.
// Provider failures do not erase previously verified memberships.
func (s *Service) resolveSavedCollections(ctx context.Context) (music.Collections, error) {
	ctx, release, err := s.metadataReadContext(ctx)
	if err != nil {
		return music.Collections{}, err
	}
	defer release()
	s.mu.Lock()
	account, access := s.account, s.libraryAPI
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return music.Collections{}, err
	}
	var result music.Collections
	if account == "" {
		result.ArtistState = statusDisconnected
		result.AlbumState = statusDisconnected
		return result, nil
	}
	artists, artistChecked, err := s.store.SavedCatalog(ctx, account, "artists")
	if err != nil {
		return result, err
	}
	albums, albumChecked, err := s.store.SavedCatalog(ctx, account, "albums")
	if err != nil {
		return result, err
	}
	result.Artists = artists
	result.Albums = albums
	provider, ok := s.engine.(interface {
		DiscoverSaved(context.Context, string) ([]music.SavedItem, error)
	})
	if access != nil {
		provider = &savedAPIProvider{service: s, access: access}
		ok = true
	}
	snapshot := s.engine.Snapshot()
	connected := snapshot.Ready && snapshot.Account == account
	result.ArtistState = s.savedState(account, "artists", artists, artistChecked, provider, ok, connected)
	result.AlbumState = s.savedState(account, "albums", albums, albumChecked, provider, ok, connected)
	return result, nil
}

func (s *Service) savedState(account, kind string, items []music.SavedItem, checked time.Time, provider interface {
	DiscoverSaved(context.Context, string) ([]music.SavedItem, error)
}, supported, connected bool) string {
	if !supported {
		return "no saved account collection in demo"
	}
	if !connected {
		return statusDisconnected
	}
	key := account + "\x00" + kind
	s.savedMu.Lock()
	forced := s.savedForce[key]
	s.savedMu.Unlock()
	if forced || checked.IsZero() || time.Since(checked) >= 30*time.Minute {
		s.startSaved(account, kind, provider)
	}
	s.savedMu.Lock()
	active := s.savedActive[key]
	failure := s.savedError[key]
	s.savedMu.Unlock()
	if active && len(items) == 0 {
		return statusLoading
	}
	if failure != nil {
		if errors.Is(failure, music.ErrLibraryAuthorizationRequired) {
			return "authorization required (m → Authorize saved library)"
		}
		var denied interface{ HTTPStatusCode() int }
		if errors.As(failure, &denied) && denied.HTTPStatusCode() == 403 {
			return "error: HTTP 403 access denied: " + failure.Error()
		}
		return "error: " + failure.Error()
	}
	if active && checked.IsZero() {
		return statusLoading
	}
	if checked.IsZero() {
		return statusLoading
	}
	if len(items) == 0 {
		return statusEmpty
	}
	return statusReady
}

func (s *Service) startSaved(account, kind string, provider interface {
	DiscoverSaved(context.Context, string) ([]music.SavedItem, error)
}) {
	key := account + "\x00" + kind
	s.savedMu.Lock()
	if s.savedClosed || s.ctx.Err() != nil || s.savedDenied[key] || time.Now().Before(s.savedRetry[key]) {
		s.savedMu.Unlock()
		return
	}
	if s.savedForce[key] {
		status, _, found, err := s.store.RequestState(s.ctx, account, s.libraryNamespace()+":saved", kind)
		if err == nil && found && status == 403 {
			err = s.store.ClearRequestState(s.ctx, account, s.libraryNamespace()+":saved", kind)
		}
		if err != nil {
			if s.savedError == nil {
				s.savedError = make(map[string]error)
			}
			s.savedError[key] = err
			s.savedMu.Unlock()
			return
		}
	}
	if cooldown := s.requestCooldown(s.ctx, account, s.libraryNamespace()+":saved", kind); cooldown != nil {
		if s.savedError == nil {
			s.savedError = make(map[string]error)
		}
		s.savedError[key] = cooldown
		s.savedMu.Unlock()
		return
	}
	if s.savedActive == nil {
		s.savedActive = make(map[string]bool)
	}
	if s.savedError == nil {
		s.savedError = make(map[string]error)
	}
	if s.savedRetry == nil {
		s.savedRetry = make(map[string]time.Time)
	}
	lease, acquireErr := s.operations.Acquire(s.ctx, "saved-catalog\x00"+key, operations.Policy{Budget: time.Minute}, true, func(ctx context.Context) error {
		items, err := provider.DiscoverSaved(ctx, kind)
		if err == nil {
			s.mu.Lock()
			same := !s.closed && s.account == account
			s.mu.Unlock()
			if !same || s.engine.Snapshot().Account != account {
				err = errors.New("account changed during saved collection discovery")
			}
		}
		if err == nil {
			err = s.store.PutSavedCatalog(ctx, account, kind, items, time.Now().UTC())
		}
		if err == nil {
			err = s.store.ClearRequestState(ctx, account, s.libraryNamespace()+":saved", kind)
		}
		if errors.Is(context.Cause(ctx), operations.ErrBudgetExceeded) && (err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
			err = operations.ErrBudgetExceeded
		}
		if err != nil && !errors.Is(err, operations.ErrBudgetExceeded) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			if recordErr := s.recordRequestFailure(account, s.libraryNamespace()+":saved", kind, err); recordErr != nil {
				err = errors.Join(err, recordErr)
			}
		}
		s.savedMu.Lock()
		s.savedActive[key] = false
		s.savedError[key] = err
		var status interface{ HTTPStatusCode() int }
		if errors.As(err, &status) && status.HTTPStatusCode() == 403 {
			if s.savedDenied == nil {
				s.savedDenied = make(map[string]bool)
			}
			s.savedDenied[key] = true
		}
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, operations.ErrClosed) {
			retryAfter := time.Minute
			var httpErr *music.ProviderHTTPError
			if errors.As(err, &httpErr) && httpErr.Status == 429 && httpErr.RetryAfter > retryAfter {
				retryAfter = httpErr.RetryAfter
			}
			deadline := time.Now().Add(retryAfter)
			if httpErr != nil && httpErr.Status == 429 && httpErr.RetryAt.After(deadline) {
				deadline = httpErr.RetryAt
			}
			if deadline.After(s.savedRetry[key]) {
				s.savedRetry[key] = deadline
			}
		} else {
			s.savedRetry[key] = time.Time{}
		}
		s.savedMu.Unlock()
		s.invalidateResult(account, music.COLLECTION, savedEntityKind)
		return err
	})
	if acquireErr != nil {
		if errors.Is(acquireErr, operations.ErrQueueFull) {
			s.savedError[key] = errors.New("retrieval queue busy")
			s.savedRetry[key] = time.Now().Add(time.Second)
		}
		s.savedMu.Unlock()
		return
	}
	delete(s.savedForce, key)
	s.savedActive[key] = true
	s.savedMu.Unlock()
	lease.Release()
}

// RetrySavedCollections re-enables discovery for the current account on the next read.
// It does not start requests itself and does not discard cached membership or errors.
func (s *Service) RetrySavedCollections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ctx.Err() != nil || s.account == "" {
		return
	}
	s.savedMu.Lock()
	defer s.savedMu.Unlock()
	if s.savedClosed {
		return
	}
	if s.savedForce == nil {
		s.savedForce = make(map[string]bool)
	}
	for _, kind := range []string{"artists", "albums"} {
		key := s.account + "\x00" + kind
		delete(s.savedDenied, key)
		var httpErr *music.ProviderHTTPError
		if !errors.As(s.savedError[key], &httpErr) || httpErr.Status != 429 || !time.Now().Before(s.savedRetry[key]) {
			delete(s.savedRetry, key)
		}
		if !s.savedActive[key] {
			s.savedForce[key] = true
		}
	}
	s.invalidateResult(s.account, music.COLLECTION, savedEntityKind)
}
