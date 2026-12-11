package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func (s *Service) cachedLyricsReadGuard(ctx context.Context, account string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.ctx.Err() != nil {
		return context.Canceled
	}
	if !s.lyricsIdentity(account) {
		return ErrLibraryNotConnected
	}
	return nil
}

// resourceResults is the Get result memo; only durable, non-pending projections
// are stored. No provider/source owns another in-memory lyrics entry.

func (s *Service) rememberLyricsResult(account, uri string, c music.LyricsComponent) {
	if c.State != music.Ready && c.State != music.Stale && c.State != music.Unavailable {
		return
	}
	deadline := c.CheckedAt.Add(24 * time.Hour)
	if c.State == music.Unavailable || c.State == music.Stale && !c.RetryAt.IsZero() {
		deadline = c.RetryAt
	}
	if !time.Now().Before(deadline) {
		return
	}
	// Native denial may become eligible for fallback when track metadata arrives.
	if c.State == music.Unavailable && c.Problem != nil && c.Problem.Provenance == s.providerID() && c.Problem.HTTPStatus != 503 && s.LyricsFallbackAvailable() {
		return
	}
	if c.Problem != nil && c.Problem.Category == problemInvalid {
		return
	}
	if c.State == music.Unavailable && c.Source == "" && s.LyricsFallbackAvailable() && (c.Problem == nil || c.Problem.HTTPStatus != 503) {
		return
	}
	r := music.Result{Value: music.LyricsDetails{LyricsComponent: c}, State: music.ReadState{Layer: music.Local, State: c.State, VerifiedAt: c.CheckedAt, NextCheck: deadline, Parts: music.LyricsPart, RefreshProblem: c.Problem}}
	s.rememberResult(account, music.LYRICS, uri, music.Query{}, r)
}

func resultMemoBytes(entries map[string]music.Result) int {
	n := 0
	for k, r := range entries {
		b, _ := json.Marshal(r.Value)
		n += len(k) + len(b) + 256
	}
	return n
}

func (s *Service) invalidateLyricsResults(account string) {
	s.albumMu.Lock()
	for key := range s.resourceResults {
		if strings.HasPrefix(key, account+"|lyrics|") || strings.HasPrefix(key, account+"|track|") {
			delete(s.resourceResults, key)
		}
	}
	order := s.resourceOrder[:0]
	for _, key := range s.resourceOrder {
		if _, ok := s.resourceResults[key]; ok {
			order = append(order, key)
		}
	}
	s.resourceOrder = order
	s.albumMu.Unlock()
}
