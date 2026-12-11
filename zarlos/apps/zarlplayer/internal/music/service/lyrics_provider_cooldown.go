package service

import (
	"context"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	lrclibCooldownAccount = "@lyrics-provider"
	lrclibCooldownService = "lrclib"
	lrclibCooldownItem    = "get"
)

// acquireLyricsFallback serializes fallback wire requests and their commits.
func (s *Service) acquireLyricsFallback(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.ctx.Err() != nil {
		return nil, context.Canceled
	}
	s.lyricsMu.Lock()
	if s.lyricsFallbackAdmission == nil {
		s.lyricsFallbackAdmission = make(chan struct{}, 1)
	}
	gate := s.lyricsFallbackAdmission
	s.lyricsMu.Unlock()
	select {
	case gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-gate
			return nil, err
		}
		if s.ctx.Err() != nil {
			<-gate
			return nil, context.Canceled
		}
		var once sync.Once
		return func() { once.Do(func() { <-gate }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.ctx.Done():
		return nil, context.Canceled
	}
}

// readLRCLIBCooldown observes the profile-wide provider deadline without renewing it.
func (s *Service) readLRCLIBCooldown(ctx context.Context) (library.LyricsRecord, error) {
	if err := ctx.Err(); err != nil {
		return library.LyricsRecord{}, err
	}
	if s.ctx.Err() != nil {
		return library.LyricsRecord{}, context.Canceled
	}
	status, retryAt, found, err := s.store.RequestState(ctx, lrclibCooldownAccount, lrclibCooldownService, lrclibCooldownItem)
	if err != nil {
		return library.LyricsRecord{}, err
	}
	if err := ctx.Err(); err != nil {
		return library.LyricsRecord{}, err
	}
	if s.ctx.Err() != nil {
		return library.LyricsRecord{}, context.Canceled
	}
	if !found || (status != 429 && status != 503) || !time.Now().Before(retryAt) {
		return library.LyricsRecord{}, nil
	}
	return library.LyricsRecord{Outcome: problemHTTP, Status: status, RetryAt: retryAt}, nil
}

// recordLRCLIBCooldown only extends a provider denial; success never clears it.
func (s *Service) recordLRCLIBCooldown(ctx context.Context, account string, status int, retryAt time.Time) error {
	if status != 429 && status != 503 {
		return nil
	}
	if err := s.store.PutRequestState(ctx, lrclibCooldownAccount, lrclibCooldownService, lrclibCooldownItem, status, retryAt); err != nil {
		return err
	}
	s.invalidateLyricsResults(account)
	return nil
}

// effectiveLRCLIBRecord overlays a shared denial in memory, not in the track cache.
func (s *Service) effectiveLRCLIBRecord(ctx context.Context, uri string, record library.LyricsRecord) (library.LyricsRecord, error) {
	gate, err := s.readLRCLIBCooldown(ctx)
	if err != nil {
		return library.LyricsRecord{}, err
	}
	if gate.Outcome == "" {
		return record, nil
	}
	now := time.Now()
	positive := !record.CheckedAt.IsZero() && record.Document.TrackURI == uri && (len(record.Document.Lines) > 0 || record.Document.Instrumental)
	if positive && now.Before(record.CheckedAt.Add(24*time.Hour)) {
		return record, nil
	}
	if now.Before(record.RetryAt) && !record.RetryAt.Before(gate.RetryAt) {
		return record, nil
	}
	merged := record
	merged.Outcome, merged.Status, merged.RetryAt = gate.Outcome, gate.Status, gate.RetryAt
	merged.FailureKind = ""
	return merged, nil
}

// fallbackLyricsRecord is used on the wire-admission path, not by the renderer.
// It distinguishes a suppressed provider request from a track-specific miss.
func (s *Service) fallbackLyricsRecord(ctx context.Context, account, uri string) (library.LyricsRecord, error) {
	raw, _, err := s.store.GetSourceLyrics(ctx, account, uri, sourceLRCLIB)
	if err != nil {
		return library.LyricsRecord{}, err
	}
	effective, err := s.effectiveLRCLIBRecord(ctx, uri, raw)
	if err != nil {
		return library.LyricsRecord{}, err
	}
	if effective.RetryAt.After(raw.RetryAt) {
		s.appendDiagnostic(music.LogEntry{Level: levelInfo, Component: sourceLRCLIB, Operation: operationGetLyrics, Message: "provider cooldown; request skipped", HTTPStatus: effective.Status, RetryAt: effective.RetryAt, Layer: music.Local, Cached: len(raw.Document.Lines) > 0 || raw.Document.Instrumental}, componentProvider)
	}
	return effective, nil
}
