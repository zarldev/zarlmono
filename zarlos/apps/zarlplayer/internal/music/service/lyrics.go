package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	lyricsMaxEntries = 64
	lyricsMaxBytes   = 8 << 20
	lyricsMaxFlights = 64
)

type lyricsAccess interface {
	Lyrics(context.Context, string) (music.Lyrics, error)
}

func copyLyrics(v music.Lyrics) music.Lyrics {
	v.Lines = append([]music.LyricLine(nil), v.Lines...)
	return v
}

// Bound even an unexpectedly large native response before exposing it to callers.
// The cache additionally accounts for entry and key overhead, not just line text.
func boundedLyrics(v music.Lyrics) music.Lyrics {
	if len(v.TrackURI) > 128 {
		v.TrackURI = strings.Clone(v.TrackURI[:128])
	}
	if len(v.Language) > 128 {
		v.Language = strings.Clone(v.Language[:128])
	}
	if len(v.Provider) > 128 {
		v.Provider = strings.Clone(v.Provider[:128])
	}
	budget := (2 << 20) - 4096 - len(v.TrackURI) - len(v.Language) - len(v.Provider)
	if budget < 0 {
		budget = 0
	}
	lines := make([]music.LyricLine, 0, min(len(v.Lines), 2000))
	for _, line := range v.Lines {
		if len(lines) >= 2000 {
			break
		}
		if budget < 32 {
			break
		}
		budget -= 32
		if len(line.Text) > budget {
			line.Text = strings.ToValidUTF8(line.Text[:budget], "")
			lines = append(lines, line)
			break
		}
		if !utf8.ValidString(line.Text) {
			line.Text = strings.ToValidUTF8(line.Text, "")
		}
		budget -= len(line.Text)
		lines = append(lines, line)
	}
	v.Lines = lines
	return v
}

func (s *Service) lyricsIdentity(account string) bool {
	s.mu.Lock()
	current := s.account
	closed := s.closed
	s.mu.Unlock()
	if closed || current == "" || current != account {
		return false
	}
	state := s.engine.Snapshot()
	return state.Ready && state.Account == account
}

// Lyrics reads a source's durable record and then, if due, calls its provider in
// the Get-owned worker. There is no source-owned RAM cache or flight.
func (s *Service) spotifyLyricsWithTimeout(ctx context.Context, account, uri string, budget time.Duration) (music.Lyrics, error) {
	var zero music.Lyrics
	if !s.validTrack(uri) {
		return zero, music.ErrLyricsInvalid
	}
	if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
		return zero, err
	}
	record, _, err := s.store.GetLyrics(ctx, account, uri)
	if err != nil {
		return zero, err
	}
	if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
		return zero, err
	}
	if v, e, due := sourceLyricsRecord(record, s.providerID(), uri); !due {
		return v, e
	}
	provider, ok := s.engine.(lyricsAccess)
	if !ok {
		return zero, music.ErrLyricsUnsupported
	}
	if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
		return zero, err
	}
	sourceCtx, stop := context.WithTimeout(ctx, budget)
	v, providerErr := provider.Lyrics(sourceCtx, uri)
	providerErr = normalizeLyricsSourceError(ctx, sourceCtx, providerErr)
	stop()
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if providerErr == nil {
		if v.TrackURI != uri {
			providerErr = music.ErrLyricsInvalid
		} else {
			v = boundedLyrics(v)
			v.Source = s.providerID()
			v.Cached = false
			v.RefreshError = ""
		}
	}
	return s.commitLyricsSource(ctx, account, uri, s.providerID(), record, v, providerErr)
}

// sourceLyricsRecord applies one absolute durable deadline, never renewing it on read.
func sourceLyricsRecord(r library.LyricsRecord, source, uri string) (music.Lyrics, error, bool) {
	now := time.Now()
	hasDoc := !r.CheckedAt.IsZero() && r.Document.TrackURI == uri && (len(r.Document.Lines) > 0 || r.Document.Instrumental)
	fresh := hasDoc && now.Before(r.CheckedAt.Add(24*time.Hour))
	if fresh || now.Before(r.RetryAt) {
		if hasDoc {
			v := copyLyrics(r.Document)
			v.Source, v.Cached = source, true
			if r.Outcome != statusSuccess {
				v.RefreshError = lyricsWarning(r)
			}
			return v, nil, false
		}
		return music.Lyrics{}, lyricsRecordError(r), false
	}
	return music.Lyrics{}, nil, true
}

func (s *Service) commitLyricsSource(ctx context.Context, account, uri, source string, previous library.LyricsRecord, value music.Lyrics, providerErr error) (music.Lyrics, error) {
	var zero music.Lyrics
	outcome, status := lyricsOutcome(providerErr)
	if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
		// An actual HTTP denial is durable even when it raced the worker deadline.
		if ctx.Err() != nil && outcome == problemHTTP && (status == 403 || status == 429 || status == 503) && s.lyricsIdentity(account) {
			writeCtx, stop := context.WithTimeout(context.WithoutCancel(s.ctx), 2*time.Second)
			r := library.LyricsRecord{Outcome: outcome, Status: status, RetryAt: time.Now().Add(lyricsTTL(providerErr)), Document: previous.Document, CheckedAt: previous.CheckedAt}
			if source == s.providerID() {
				_ = s.store.PutLyrics(writeCtx, account, uri, r)
			} else if s.fallbackAllowed(writeCtx, account) {
				_ = s.store.PutSourceLyrics(writeCtx, account, uri, source, r)
			}
			stop()
		}
		return zero, err
	}
	if ttl := lyricsTTL(providerErr); ttl > 0 {
		next := library.LyricsRecord{Outcome: outcome, Status: status, RetryAt: time.Now().Add(ttl)}
		if errors.Is(providerErr, errLyricsSourceTimeout) {
			next.FailureKind = problemTimeout
		} else if errors.Is(providerErr, errLyricsSourceRequest) {
			next.FailureKind = operationRequest
		}
		if providerErr == nil {
			next.Document = value
			next.CheckedAt = time.Now()
		} else {
			next.Document, next.CheckedAt = previous.Document, previous.CheckedAt
		}
		if source == sourceLRCLIB {
			err := s.store.PutSourceLyrics(ctx, account, uri, source, next)
			if err != nil {
				return zero, err
			}
		} else {
			err := s.store.PutLyrics(ctx, account, uri, next)
			if err != nil {
				return zero, err
			}
		}
		if providerErr != nil && !previous.CheckedAt.IsZero() {
			value = copyLyrics(previous.Document)
			value.Source = source
			value.Cached = true
			value.RefreshError = lyricsWarning(next)
			providerErr = nil
		}
	}
	if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
		return zero, err
	}
	return value, providerErr
}

func lyricsRecordError(r library.LyricsRecord) error {
	switch r.Outcome {
	case statusUnavailable:
		return music.ErrLyricsUnavailable
	case problemUnsupported:
		return music.ErrLyricsUnsupported
	case problemHTTP:
		return &music.LyricsHTTPError{Status: r.Status, RetryAfter: time.Until(r.RetryAt)}
	case problemTransient:
		switch r.FailureKind {
		case problemTimeout:
			return errLyricsSourceTimeout
		case operationRequest:
			return errLyricsSourceRequest
		default:
			return errLyricsSourceTransient
		}
	default:
		return errors.New("lyrics temporarily unavailable")
	}
}

func lyricsWarning(r library.LyricsRecord) string {
	if r.FailureKind == problemTimeout {
		return lyricsRequestTimedOut
	}
	if r.FailureKind == operationRequest {
		return lyricsRequestFailed
	}
	switch r.Outcome {
	case problemHTTP:
		return (music.LyricsHTTPError{Status: r.Status}).Error()
	case statusUnavailable:
		return music.ErrLyricsUnavailable.Error()
	case problemUnsupported:
		return music.ErrLyricsUnsupported.Error()
	default:
		return "lyrics refresh unavailable"
	}
}

func lyricsOutcome(err error) (string, int) {
	if err == nil {
		return statusSuccess, 0
	}
	if errors.Is(err, music.ErrLyricsUnavailable) {
		return statusUnavailable, 0
	}
	if errors.Is(err, music.ErrLyricsUnsupported) {
		return problemUnsupported, 0
	}
	var h *music.LyricsHTTPError
	if errors.As(err, &h) {
		return problemHTTP, h.Status
	}
	var hv music.LyricsHTTPError
	if errors.As(err, &hv) {
		return problemHTTP, hv.Status
	}
	if errors.Is(err, errLyricsSourceTimeout) {
		return problemTransient, 0
	}
	return problemTransient, 0
}

func lyricsTTL(err error) time.Duration {
	if err == nil {
		return 24 * time.Hour
	}
	if errors.Is(err, music.ErrLyricsUnavailable) || errors.Is(err, music.ErrLyricsUnsupported) {
		return time.Hour
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, music.ErrLyricsInvalid) || errors.Is(err, ErrLibraryNotConnected) {
		return 0
	}
	var httpErr *music.LyricsHTTPError
	if !errors.As(err, &httpErr) {
		var value music.LyricsHTTPError
		if errors.As(err, &value) {
			httpErr = &value
		}
	}
	if httpErr != nil {
		switch httpErr.Status {
		case 404:
			return time.Hour
		case 401, 403:
			return 5 * time.Minute
		case 429, 503:
			if httpErr.RetryAfter > time.Minute {
				return httpErr.RetryAfter
			}
		}
	}
	return time.Minute
}
