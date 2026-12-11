package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

var ErrSavedLibraryUnavailable = errors.New("artist discography unavailable")

func copyArtistItems(items []music.SavedItem) []music.SavedItem {
	if items == nil {
		return []music.SavedItem{}
	}
	out := make([]music.SavedItem, len(items))
	copy(out, items)
	for i := range out {
		out[i].ArtistIDs = append([]string(nil), items[i].ArtistIDs...)
	}
	return out
}

func validArtistURI(uri string) bool {
	const prefix = "spotify:artist:"
	if len(uri) != len(prefix)+22 || uri[:len(prefix)] != prefix {
		return false
	}
	for _, ch := range uri[len(prefix):] {
		if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') {
			return false
		}
	}
	return true
}

// ArtistAlbums is an explicit bulk compatibility adapter. UI reads should use Get for one page.
func (s *Service) ArtistAlbums(ctx context.Context, artistURI string) ([]music.SavedItem, error) {
	return s.bulkArtistAlbums(ctx, artistURI, music.PreferLocal)
}

// RefreshArtistAlbums explicitly revalidates each requested page, stopping on the first refusal.
func (s *Service) RefreshArtistAlbums(ctx context.Context, artistURI string) ([]music.SavedItem, error) {
	return s.bulkArtistAlbums(ctx, artistURI, music.Revalidate)
}

func (s *Service) bulkArtistAlbums(ctx context.Context, artistURI string, policy music.ReadPolicy) ([]music.SavedItem, error) {
	if !validArtistURI(artistURI) {
		return nil, music.ErrLibraryAuthorizationConfig
	}
	items := []music.SavedItem{}
	seen := make(map[string]bool)
	offset := 0
	for range 100 {
		result, err := s.Get(ctx, music.ARTIST, artistURI, music.Query{Policy: policy, Parts: music.Metadata | music.ArtistAlbumsPart, Offset: offset})
		if err != nil {
			return items, err
		}
		details, ok := result.Value.(music.ArtistDetails)
		if !ok {
			return items, music.ErrUnsupported
		}
		page := details.Albums
		for _, item := range page.Albums {
			if item.ID != "" && !seen[item.ID] {
				seen[item.ID] = true
				items = append(items, item)
			}
		}
		if problem := result.State.RefreshProblem; problem != nil {
			if problem.HTTPStatus != 0 {
				retry := time.Until(problem.RetryAt)
				if problem.RetryAt.IsZero() || retry < 0 {
					retry = 0
				}
				return items, &music.ProviderHTTPError{Status: problem.HTTPStatus, RetryAt: problem.RetryAt, RetryAfter: retry, RetryAfterPresent: problem.RetryAfterPresent, FromCooldown: problem.FromCooldown, Operation: problem.Operation}
			}
			return items, music.ProblemError{Problem: *problem}
		}
		if page.ArtistURI == "" {
			return items, errors.New("artist albums page unavailable")
		}
		if page.Complete {
			return items, nil
		}
		if page.NextOffset <= offset || page.NextOffset > 990 {
			return items, errors.New("artist albums pagination incomplete")
		}
		offset = page.NextOffset
	}
	return items, errors.New("artist albums pagination limit reached")
}

// requestCooldown fails closed on storage errors and reconstructs only safe HTTP metadata.
func (s *Service) requestCooldown(ctx context.Context, account, service, item string) error {
	operation := ""
	switch service {
	case s.libraryNamespace() + ":catalog-search":
		operation = "catalog search"
	case s.libraryNamespace() + ":artist-albums":
		operation = "artist albums"
	case s.libraryNamespace() + ":saved":
		switch item {
		case "albums":
			operation = "saved albums"
		case "artists":
			operation = "followed artists"
		}
	}
	if strings.HasPrefix(service, s.libraryNamespace()+":") {
		_, deadline, found, err := s.store.RequestState(ctx, account, s.libraryNamespace(), "api")
		if err != nil {
			return fmt.Errorf("read Web API cooldown: %w", err)
		}
		if found && time.Now().Before(deadline) {
			return &music.ProviderHTTPError{Status: 429, RetryAfter: time.Until(deadline), RetryAt: deadline, FromCooldown: true, Operation: operation}
		}
	}
	status, deadline, found, err := s.store.RequestState(ctx, account, service, item)
	if err != nil {
		return fmt.Errorf("read request cooldown: %w", err)
	}
	if found && time.Now().Before(deadline) {
		return &music.ProviderHTTPError{Status: status, RetryAfter: time.Until(deadline), RetryAt: deadline, FromCooldown: true, Operation: operation}
	}
	return nil
}

func (s *Service) recordRequestFailure(account, service, item string, failure error) error {
	var httpErr *music.ProviderHTTPError
	var statusErr interface{ HTTPStatusCode() int }
	status := 0
	if errors.As(failure, &httpErr) {
		status = httpErr.Status
	} else if errors.As(failure, &statusErr) {
		status = statusErr.HTTPStatusCode()
	}
	if status != 429 && status != 403 && status != 503 {
		return nil
	}
	now := time.Now()
	// RequestState stores Unix nanoseconds in SQLite; never let a valid but
	// distant server deadline wrap into a negative or already-expired value.
	maxDeadline := time.Unix(0, int64(^uint64(0)>>1)).UTC()
	var deadline time.Time
	if httpErr != nil && httpErr.RetryAt.After(now) {
		deadline = httpErr.RetryAt
	} else {
		delay := time.Minute
		if status == 403 {
			delay = 5 * time.Minute
		}
		if status == 429 && httpErr != nil && httpErr.RetryAfter > 0 {
			delay = httpErr.RetryAfter
		}
		deadline = now.Add(delay)
	}
	if deadline.After(maxDeadline) {
		deadline = maxDeadline
	}
	s.mu.Lock()
	same := account != "" && s.account == account
	s.mu.Unlock()
	if !same {
		return nil
	}
	// An admitted worker owns these bounded local writes even after request cancellation.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 2*time.Second)
	defer cancel()
	var writeErr error
	if err := s.store.PutRequestState(writeCtx, account, service, item, status, deadline); err != nil {
		writeErr = fmt.Errorf("write request cooldown: %w", err)
	}
	if status == 429 && httpErr != nil && strings.HasPrefix(service, s.libraryNamespace()+":") {
		if err := s.store.PutRequestState(writeCtx, account, s.libraryNamespace(), "api", 429, deadline); err != nil {
			writeErr = errors.Join(writeErr, fmt.Errorf("write Web API cooldown: %w", err))
		}
	}
	return writeErr
}
