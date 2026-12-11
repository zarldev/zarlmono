package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

// ErrLyricsFallbackConsentRequired is retained for compatibility; lyrics requests do not return it.
var ErrLyricsFallbackConsentRequired = errors.New("lyrics fallback requires permission")

type lyricsFallbackProvider interface {
	Lyrics(context.Context, music.Track) (music.Lyrics, error)
}

// EnableLyricsFallback only configures a provider; it never initiates a request.
func (s *Service) EnableLyricsFallback(provider interface {
	Lyrics(context.Context, music.Track) (music.Lyrics, error)
}) {
	s.lyricsMu.Lock()
	s.lyricsFallback = provider
	s.lyricsMu.Unlock()
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if account != "" {
		s.operations.CancelMatching(func(key string) bool { return strings.HasPrefix(key, account+"|lyrics|") })
		s.invalidateLyricsResults(account)
	}
}
func (s *Service) LyricsFallbackAvailable() bool {
	s.lyricsMu.Lock()
	defer s.lyricsMu.Unlock()
	return s.lyricsFallback != nil
}

func (s *Service) fallbackIdentity() (string, error) {
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if !s.lyricsIdentity(account) {
		return "", ErrLibraryNotConnected
	}
	return account, nil
}

// LyricsFallbackConsent reads the persisted preference without changing it.
func (s *Service) LyricsFallbackConsent(ctx context.Context) (bool, error) {
	ctx, release, err := s.metadataReadContext(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	account, err := s.fallbackIdentity()
	if err != nil {
		return false, err
	}
	allowed, found, err := s.store.LyricsFallbackSetting(ctx, account)
	if err == nil && !s.lyricsIdentity(account) {
		return false, ErrLibraryNotConnected
	}
	return err == nil && (!found || allowed) && s.LyricsFallbackAvailable(), err
}

// SetLyricsFallbackConsent changes the account-specific fallback preference.
func (s *Service) SetLyricsFallbackConsent(ctx context.Context, allow bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.ctx.Err() != nil {
		return context.Canceled
	}
	account, err := s.fallbackIdentity()
	if err != nil {
		if s.ctx.Err() != nil {
			return context.Canceled
		}
		return err
	}
	return s.SetLyricsFallbackConsentForAccount(ctx, account, allow)
}

// SetLyricsFallbackConsentForAccount binds the UI action to the disclosed account.
func (s *Service) SetLyricsFallbackConsentForAccount(ctx context.Context, expected string, allow bool) error {
	ctx, release, err := s.metadataReadContext(ctx)
	if err != nil {
		return err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.ctx.Err() != nil {
		return context.Canceled
	}
	if expected == "" || !s.lyricsIdentity(expected) {
		if s.ctx.Err() != nil {
			return context.Canceled
		}
		return ErrLibraryNotConnected
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.ctx.Err() != nil {
		return context.Canceled
	}
	if !s.lyricsIdentity(expected) {
		return ErrLibraryNotConnected
	}
	if err := s.store.SetLyricsFallbackSetting(ctx, expected, allow); err != nil {
		return err
	}
	// Revoke the Get-owned lyrics workers, not unrelated track metadata workers.
	if !allow {
		s.operations.CancelMatching(func(key string) bool { return strings.HasPrefix(key, expected+"|lyrics|") })
	}
	s.invalidateLyricsResults(expected)
	if s.ctx.Err() != nil {
		return context.Canceled
	}
	if !s.lyricsIdentity(expected) {
		return ErrLibraryNotConnected
	}
	return ctx.Err()
}

func eligibleLyricsFallback(err error) bool {
	if errors.Is(err, music.ErrLyricsUnavailable) || errors.Is(err, music.ErrLyricsUnsupported) {
		return true
	}
	if errors.Is(err, errLyricsSourceTimeout) || errors.Is(err, errLyricsSourceRequest) || errors.Is(err, errLyricsSourceTransient) {
		return true
	}
	status, ok := lyricsHTTPStatus(err)
	return ok && (status == 401 || status == 403 || status == 429 || status >= 500 && status <= 599)
}

func lyricsHTTPStatus(err error) (int, bool) {
	var h *music.LyricsHTTPError
	if errors.As(err, &h) && h != nil {
		return h.Status, true
	}
	var v music.LyricsHTTPError
	if errors.As(err, &v) {
		return v.Status, true
	}
	return 0, false
}

// Lyrics is the compatibility entry point; Get owns the resource and flight.
func (s *Service) Lyrics(ctx context.Context, uri string) (music.Lyrics, error) {
	if !s.validTrack(uri) {
		return music.Lyrics{}, music.ErrLyricsInvalid
	}
	r, err := s.Get(ctx, music.LYRICS, uri, music.Query{})
	if err != nil {
		return music.Lyrics{}, err
	}
	d, ok := r.Value.(music.LyricsDetails)
	if !ok {
		return music.Lyrics{}, music.ErrLyricsInvalid
	}
	if d.State == music.Unavailable || d.State == music.Pending {
		if d.Problem != nil {
			if d.Problem.Category == "capacity" {
				return music.Lyrics{}, operations.ErrQueueFull
			}
			if d.Problem.Category == problemTimeout && d.Problem.Provenance == componentRetrieval {
				return music.Lyrics{}, &RetrievalTimeoutError{RetryAt: d.Problem.RetryAt}
			}
			if d.Problem.Category == problemInvalid {
				return music.Lyrics{}, music.ErrLyricsInvalid
			}
			if d.Problem.Category == problemUnsupported {
				return music.Lyrics{}, music.ErrLyricsUnsupported
			}
			if d.Problem.HTTPStatus != 0 {
				return music.Lyrics{}, &music.LyricsHTTPError{Status: d.Problem.HTTPStatus, RetryAfter: time.Until(d.Problem.RetryAt)}
			}
		}
		return music.Lyrics{}, music.ErrLyricsUnavailable
	}
	return copyLyrics(d.Document), nil
}

// resolveLyrics runs the local-positive, then source-specific retry plan within
// the single Get-owned flight. A negative source never masks an untried source.
func (s *Service) resolveLyrics(ctx context.Context, account, uri string) (music.Lyrics, error) {
	return s.resolveLyricsWithTimeout(ctx, account, uri, 8*time.Second)
}

// Each provider has its own deadline inside the bounded Get-owned flight.
func (s *Service) resolveLyricsWithTimeout(ctx context.Context, account, uri string, budget time.Duration) (music.Lyrics, error) {
	var zero music.Lyrics
	if !s.validTrack(uri) {
		return zero, music.ErrLyricsInvalid
	}
	if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
		return zero, err
	}
	projection, err := s.loadLyricsComponent(ctx, account, uri)
	if err != nil {
		return zero, err
	}
	if projection.State == music.Ready {
		return copyLyrics(projection.Document), nil
	}
	native, nativeErr := s.spotifyLyricsWithTimeout(ctx, account, uri, budget)
	if nativeErr == nil && native.Cached && projection.State == music.Stale && projection.Source == s.providerID() && projection.Problem != nil && projection.Problem.Provenance == s.providerID() {
		switch {
		case projection.Problem.HTTPStatus != 0:
			nativeErr = &music.LyricsHTTPError{Status: projection.Problem.HTTPStatus}
		case projection.Problem.Category == problemTransient:
			nativeErr = errLyricsSourceTimeout
		default:
			nativeErr = music.ErrLyricsUnavailable
		}
	}
	if nativeErr == nil {
		return native, nil
	}
	if !eligibleLyricsFallback(nativeErr) || !s.LyricsFallbackAvailable() {
		return zero, nativeErr
	}
	if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
		return zero, err
	}
	allow, found, err := s.store.LyricsFallbackSetting(ctx, account)
	if err != nil {
		return zero, err
	}
	if found && !allow {
		return zero, nativeErr
	}
	if status, ok := lyricsHTTPStatus(nativeErr); ok {
		cached := projection.Problem != nil && time.Now().Before(projection.Problem.RetryAt)
		message := "source unavailable; trying fallback"
		if cached {
			message = "cached source unavailable; trying fallback"
		}
		s.appendDiagnostic(music.LogEntry{Level: levelInfo, Component: safeComponent(s.providerID()), Operation: operationGetLyrics, Message: message, HTTPStatus: status, Cached: cached}, componentProvider)
	}
	if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
		return zero, err
	}
	record, err := s.fallbackLyricsRecord(ctx, account, uri)
	if err != nil {
		return zero, err
	}
	if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
		return zero, err
	}
	if v, e, due := sourceLyricsRecord(record, sourceLRCLIB, uri); !due {
		return v, sourceFallbackError(e)
	}
	track, err := s.fallbackTrackMetadata(ctx, account, uri)
	if err != nil {
		return zero, err
	}
	if !s.fallbackAllowed(ctx, account) {
		return zero, ErrLibraryNotConnected
	}
	// Only the LRCLIB wire path waits here; cached text and audio controls do not.
	release, err := s.acquireLyricsFallback(ctx)
	if err != nil {
		return zero, err
	}
	defer release()
	// Another track may have populated the cache or installed a provider-wide
	// cooldown while this request waited. Never issue a burst after a denial.
	record, err = s.fallbackLyricsRecord(ctx, account, uri)
	if err != nil {
		return zero, err
	}
	if v, e, due := sourceLyricsRecord(record, sourceLRCLIB, uri); !due {
		return v, sourceFallbackError(e)
	}
	if !s.fallbackAllowed(ctx, account) {
		return zero, ErrLibraryNotConnected
	}
	s.lyricsMu.Lock()
	provider := s.lyricsFallback
	s.lyricsMu.Unlock()
	if provider == nil {
		return zero, music.ErrLyricsUnsupported
	}
	s.appendDiagnostic(music.LogEntry{Level: levelInfo, Component: sourceLRCLIB, Operation: operationGetLyrics, Message: "requesting fallback lyrics", Layer: music.Provider}, "")
	sourceCtx, stop := context.WithTimeout(ctx, budget)
	v, providerErr := provider.Lyrics(sourceCtx, track)
	status, httpResponse := lyricsHTTPStatus(providerErr)
	denied := httpResponse && (status == 429 || status == 503)
	if denied {
		// Provider status is profile-wide, not private lyrics content. Persist
		// the actual response before caller cancellation or preference changes
		// can discard publication; a read or skipped request never renews it.
		writeCtx, finish := context.WithTimeout(context.WithoutCancel(s.ctx), 2*time.Second)
		gateErr := s.recordLRCLIBCooldown(writeCtx, account, status, time.Now().Add(lyricsTTL(providerErr)))
		finish()
		if gateErr != nil {
			// Keep the real HTTP response and still attempt the independent
			// per-track cache write; a storage hiccup must not erase either.
			s.appendDiagnostic(music.LogEntry{Level: levelWarning, Component: sourceLRCLIB, Operation: operationGetLyrics, Message: "provider cooldown could not be saved", HTTPStatus: status, Layer: music.Local}, componentProvider)
		}
	}
	if !denied {
		providerErr = normalizeLyricsSourceError(ctx, sourceCtx, providerErr)
	}
	stop()
	if err := ctx.Err(); err != nil {
		if denied {
			// Keep an observed denial durable even if a track switch cancels
			// publication immediately after the HTTP response arrived.
			_, _ = s.commitLyricsSource(ctx, account, uri, sourceLRCLIB, record, music.Lyrics{}, providerErr)
		}
		return zero, err
	}
	if providerErr == nil {
		v = boundedLyrics(v)
		v.Source = sourceLRCLIB
		if v.TrackURI != uri || (len(v.Lines) == 0 && !v.Instrumental) {
			providerErr = music.ErrLyricsInvalid
		}
		v.Cached = false
		v.RefreshError = ""
	}
	if ctx.Err() == nil && !s.fallbackAllowed(ctx, account) {
		return zero, ErrLibraryNotConnected
	}
	v, err = s.commitLyricsSource(ctx, account, uri, sourceLRCLIB, record, v, providerErr)
	return v, sourceFallbackError(err)
}

var errLyricsSourceTimeout = errors.New("lyrics source timed out")
var errLyricsSourceRequest = errors.New("lyrics source request failed")
var errLyricsSourceTransient = errors.New("lyrics source temporarily unavailable")

// Classify only errors from a source call, before its context is stopped.
// Request cancellation remains cancellation; source timeouts and transport
// failures are distinct from a real HTTP response and from old unknown records.
func normalizeLyricsSourceError(overall, source context.Context, err error) error {
	if overall.Err() != nil {
		return overall.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) || source.Err() == context.DeadlineExceeded {
		return errLyricsSourceTimeout
	}
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, music.ErrLyricsUnavailable) || errors.Is(err, music.ErrLyricsUnsupported) || errors.Is(err, music.ErrLyricsInvalid) {
		return err
	}
	if _, ok := lyricsHTTPStatus(err); ok {
		return err
	}
	var timed interface{ Timeout() bool }
	if errors.As(err, &timed) && timed.Timeout() {
		return errLyricsSourceTimeout
	}
	return errLyricsSourceRequest
}

var errLyricsMetadataUnavailable = errors.New("lyrics metadata unavailable")

func sourceFallbackError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var source interface{ LyricsSource() string }
	if !errors.As(err, &source) {
		return &sourceLyricsError{cause: err}
	}
	return err
}

func (s *Service) fallbackAllowed(ctx context.Context, account string) bool {
	if !s.lyricsIdentity(account) || ctx.Err() != nil {
		return false
	}
	allowed, found, err := s.store.LyricsFallbackSetting(ctx, account)
	return err == nil && (!found || allowed) && s.lyricsIdentity(account) && ctx.Err() == nil
}

// fallbackTrackMetadata fills only missing or older fields for the exact track URI.
func (s *Service) fallbackTrackMetadata(ctx context.Context, account, uri string) (music.Track, error) {
	track := s.engine.Snapshot().Track
	if track.URI != uri || strings.TrimSpace(track.Title) == "" || strings.TrimSpace(track.Artist) == "" || track.DurationMS <= 0 {
		tracks, e := s.store.GetTrackMetadata(ctx, account, []string{uri})
		if e != nil {
			return music.Track{}, e
		}
		stored := tracks[uri].Track
		if stored.URI == uri {
			// Only exact-URI canonical data may fill gaps. Newer nonempty values win.
			newer := stored.MetadataCheckedAt.After(track.MetadataCheckedAt)
			if track.URI != uri {
				track = music.Track{URI: uri}
			}
			if strings.TrimSpace(stored.Title) != "" && (newer || strings.TrimSpace(track.Title) == "") {
				track.Title = stored.Title
			}
			if strings.TrimSpace(stored.Artist) != "" && (newer || strings.TrimSpace(track.Artist) == "") {
				track.Artist = stored.Artist
			}
			if strings.TrimSpace(stored.Album) != "" && (newer || strings.TrimSpace(track.Album) == "") {
				track.Album = stored.Album
			}
			if stored.DurationMS > 0 && (newer || track.DurationMS <= 0) {
				track.DurationMS = stored.DurationMS
			}
			if len(stored.Artists) > 0 && (newer || len(track.Artists) == 0) {
				track.Artists = append([]music.Artist(nil), stored.Artists...)
			}
		}
	}
	if track.URI != uri || strings.TrimSpace(track.Title) == "" || strings.TrimSpace(track.Artist) == "" || track.DurationMS <= 0 {
		return music.Track{}, errLyricsMetadataUnavailable
	}
	return track, nil
}
