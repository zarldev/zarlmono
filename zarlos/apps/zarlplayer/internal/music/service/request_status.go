package service

import (
	"context"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// LibraryRequestStatus reads the current account's shared Web API cooldown only.
// Persisted request state cannot establish whether a Retry-After header was present.
func (s *Service) LibraryRequestStatus(caller context.Context) (music.RequestStatus, error) {
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return music.RequestStatus{}, err
	}
	defer release()
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if !s.cacheIdentity(account) {
		return music.RequestStatus{}, nil
	}
	status, deadline, found, err := s.store.RequestState(ctx, account, s.libraryNamespace(), "api")
	if err != nil {
		return music.RequestStatus{}, err
	}
	if err := ctx.Err(); err != nil {
		return music.RequestStatus{}, err
	}
	if !s.cacheIdentity(account) || !found || status != 429 || !time.Now().Before(deadline) {
		return music.RequestStatus{}, nil
	}
	return music.RequestStatus{Operation: "Spotify Web API", HTTPStatus: 429, RetryAt: deadline, LocalCooldown: true}, nil
}
