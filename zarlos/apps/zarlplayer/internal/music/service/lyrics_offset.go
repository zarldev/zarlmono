package service

import (
	"context"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// applyLyricsOffset decorates a canonical component without changing wire timestamps.
func (s *Service) applyLyricsOffset(ctx context.Context, account, uri string, c *music.LyricsComponent) error {
	if c.Document.TrackURI != uri || c.Source == "" {
		return nil
	}
	offset, set, err := s.store.GetLyricsOffset(ctx, account, uri, c.Source)
	if err != nil {
		return err
	}
	c.Document.OffsetMS, c.Document.OffsetSet = offset, set
	return nil
}

// SetLyricsOffset captures the current account for callers without an account identity.
func (s *Service) SetLyricsOffset(caller context.Context, trackURI, source string, offsetMS int64) error {
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	return s.SetLyricsOffsetForAccount(caller, account, trackURI, source, offsetMS)
}

// SetLyricsOffsetForAccount updates only a verified local lyric identity for the
// expected account; it never fetches lyrics from a provider or controls playback.
func (s *Service) SetLyricsOffsetForAccount(caller context.Context, expectedAccount, trackURI, source string, offsetMS int64) error {
	if offsetMS < -5000 || offsetMS > 5000 || len(source) == 0 || len(source) > 64 {
		return music.ErrInvalidRef
	}
	ref, err := s.identify(music.TRACK, trackURI)
	if err != nil || ref.ID != trackURI {
		return music.ErrInvalidRef
	}
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.lyricsOffsetIdentity(expectedAccount) {
		return ErrLibraryNotConnected
	}
	// The selected source must be a document actually present in this account's local cache.
	c, err := s.loadLyricsComponent(ctx, expectedAccount, trackURI)
	if err != nil {
		return err
	}
	if c.Document.TrackURI != trackURI || c.Source != source || (source != s.providerID() && source != sourceLRCLIB) {
		return music.ErrInvalidRef
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.lyricsOffsetIdentity(expectedAccount) {
		return ErrLibraryNotConnected
	}
	s.lyricsOffsetPublication.Lock()
	defer s.lyricsOffsetPublication.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.lyricsOffsetIdentity(expectedAccount) {
		return ErrLibraryNotConnected
	}
	if err := s.store.PutLyricsOffset(ctx, expectedAccount, trackURI, source, offsetMS); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.lyricsOffsetIdentity(expectedAccount) {
		return ErrLibraryNotConnected
	}
	s.invalidateResult(expectedAccount, music.LYRICS, trackURI)
	s.invalidateResult(expectedAccount, music.TRACK, trackURI)
	s.mu.Lock()
	if s.account == expectedAccount && !s.closed {
		key := expectedAccount + "|" + trackURI
		if d, ok := s.trackDetails[key]; ok && d.Lyrics.Source == source && d.Lyrics.Document.TrackURI == trackURI {
			d.Lyrics.Document.OffsetMS, d.Lyrics.Document.OffsetSet = offsetMS, true
			s.trackDetails[key] = d
		}
	}
	s.mu.Unlock()
	return nil
}

// Unlike cacheIdentity, a preference write requires the live engine to confirm
// the same account; an empty snapshot cannot authorize a durable write.
func (s *Service) lyricsOffsetIdentity(expected string) bool {
	if expected == "" || !s.cacheIdentity(expected) {
		return false
	}
	return s.engine.Snapshot().Account == expected
}
