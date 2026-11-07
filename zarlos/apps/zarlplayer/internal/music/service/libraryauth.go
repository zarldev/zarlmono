package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// savedAPIProvider keeps saved membership separate from the native engine's
// optional restore, playlist catalog and version capabilities.
type savedAPIProvider struct {
	service *Service
	access  music.LibraryProvider
}

func (e *savedAPIProvider) DiscoverSaved(ctx context.Context, kind string) ([]music.SavedItem, error) {
	e.service.mu.Lock()
	account, closed := e.service.account, e.service.closed
	e.service.mu.Unlock()
	state := e.service.engine.Snapshot()
	if closed || ctx.Err() != nil {
		return nil, context.Canceled
	}
	if account == "" || !state.Ready || state.Account != account {
		return nil, ErrLibraryNotConnected
	}
	items, err := e.access.DiscoverSaved(ctx, account, kind)
	if errors.Is(err, music.ErrLibraryAuthorizationRequired) {
		return nil, fmt.Errorf("authorization required (m → Authorize saved library): %w", err)
	}
	return items, err
}

// EnableSavedLibrary transfers ownership of access to the service. Call once
// during normal startup, before any saved collections can be requested.
func (s *Service) EnableSavedLibrary(access music.LibraryProvider) error {
	if access == nil {
		return errors.New("saved library access is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ctx.Err() != nil {
		return context.Canceled
	}
	if s.libraryAPI != nil {
		return errors.New("saved library access already enabled")
	}
	s.libraryAPI = access
	return nil
}

// AuthorizeSavedLibrary is strictly opt-in. It does not discover, refresh or
// retrieve cached grants on its own; the next SavedCollections read does that.
func (s *Service) AuthorizeSavedLibrary(ctx context.Context, showURL func(string)) error {
	s.commands.Lock()
	defer s.commands.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.ctx, cancel)
	defer func() { stop(); cancel() }()
	if err := s.commandContextErr(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	access, account := s.libraryAPI, s.account
	s.mu.Unlock()
	if access == nil {
		return errors.New("saved library authorization unavailable")
	}
	state := s.engine.Snapshot()
	if account == "" || !state.Ready || state.Account != account {
		return ErrLibraryNotConnected
	}
	authorizer, ok := access.(music.LibraryAuthorizer)
	if !ok {
		return fmt.Errorf("authorization not supported by this library provider: %w", music.ErrLibraryAuthorizationConfig)
	}
	if err := authorizer.Authorize(ctx, account, showURL); err != nil {
		return err
	}
	// Clear failed-grant backoff without starting discovery here.
	s.RetrySavedCollections()
	return nil
}
