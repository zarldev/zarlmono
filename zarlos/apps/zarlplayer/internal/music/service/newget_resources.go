package service

import (
	"context"
	"errors"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

// A completion channel identifies one admitted worker, even after a replacement
// worker for the same resource key has started. Entries are kept until both the
// worker and all of its Get leases have finished.
type resourceOutcome struct {
	lyrics music.LyricsComponent
	track  music.CachedTrack
	found  bool
}

type resourceFlight = ResourceFlight

func (s *Service) acquireResourceFlight(caller context.Context, key string, policy operations.Policy, background bool, run func(context.Context, *resourceOutcome) error) (*resourceFlight, error) {
	return s.flights.Acquire(caller, key, policy, background, func(ctx context.Context) (ResourceOutcome, error) {
		var outcome resourceOutcome
		err := run(ctx, &outcome)
		return ResourceOutcome{Lyrics: outcome.lyrics, Track: outcome.track, Found: outcome.found}, err
	})
}

// Resource results live in the canonical memo/store; leases only own execution.
const (
	trackOperationBudget  = 30 * time.Second
	lyricsOperationBudget = 20 * time.Second
)

func (s *Service) rememberTrack(account string, d music.TrackDetails) {
	if !s.cacheIdentity(account) {
		return
	}
	s.mu.Lock()
	if s.account == account && !s.closed {
		if s.trackDetails == nil {
			s.trackDetails = make(map[string]music.TrackDetails)
		}
		if len(s.trackDetails) >= 64 {
			for k := range s.trackDetails {
				delete(s.trackDetails, k)
				break
			}
		}
		s.trackDetails[account+"|"+d.Track.URI] = d.Clone()
	}
	s.mu.Unlock()
}

// startResourceFlight joins a foreground request, unless background is explicitly
// requested for an Updated notification (TRACK enrichment or stale LYRICS).
func (s *Service) startResourceFlight(account, uri string, callers ...context.Context) (*resourceFlight, error) {
	caller, background := s.ctx, true // PlayEntity enrichment is explicitly retained.
	if len(callers) > 0 {
		caller, background = callers[0], false
	}
	key := account + "|lyrics|" + uri
	return s.acquireResourceFlight(caller, key, operations.Policy{Budget: lyricsOperationBudget}, background, func(ctx context.Context, outcome *resourceOutcome) error {
		value, fetchErr := s.resolveLyrics(ctx, account, uri)
		component := music.LyricsComponent{State: music.Unavailable}
		if fetchErr == nil && (len(value.Lines) > 0 || value.Instrumental) {
			component = music.LyricsComponent{Document: copyLyrics(value), Source: value.Source, State: music.Ready, CheckedAt: time.Now()}
		} else if fetchErr != nil {
			component.Problem = lyricsFetchProblem(fetchErr, value.Source)
		}
		if fetchErr == nil && value.Source == sourceLRCLIB {
			layer := music.Provider
			if value.Cached {
				layer = music.Local
			}
			s.appendDiagnostic(music.LogEntry{Level: levelInfo, Component: sourceLRCLIB, Operation: operationGetLyrics, Message: "lyrics source resolved", Layer: layer, Cached: value.Cached}, "")
		}
		if s.cacheIdentity(account) && ctx.Err() == nil {
			if c, err := s.loadLyricsComponent(ctx, account, uri); err == nil {
				if fetchErr == nil && component.State == music.Ready && !value.Cached {
					component.CheckedAt, component.RetryAt = c.CheckedAt, c.RetryAt
				} else if c.State != music.Pending {
					component = c
				}
				if fetchErr != nil && component.State == music.Unavailable && (component.Problem == nil || component.Problem.Category != statusDisabled) {
					component.Problem = lyricsFetchProblem(fetchErr, component.Source)
					if component.Problem.RetryAt.IsZero() {
						component.Problem.RetryAt = component.RetryAt
					}
					if component.Problem.Provenance == "" {
						component.Problem.Provenance = s.logProviderComponent()
					}
				}
			}
			s.lyricsOffsetPublication.Lock()
			defer s.lyricsOffsetPublication.Unlock()
			// The wire result may outrank the durable projection; read the latest
			// local preference for its actual source immediately before publication.
			if err := s.applyLyricsOffset(ctx, account, uri, &component); err != nil {
				return err
			}
			s.mu.Lock()
			if s.account == account && !s.closed && ctx.Err() == nil {
				if d, ok := s.trackDetails[account+"|"+uri]; ok {
					d.Lyrics = component
					s.trackDetails[account+"|"+uri] = d
				}
			}
			s.mu.Unlock()
			s.rememberLyricsResult(account, uri, component)
		}
		outcome.lyrics = component
		return fetchErr
	})
}

func lyricsFetchProblem(err error, source string) *music.Problem {
	p := albumRefreshProblem(err, time.Time{})
	if errors.Is(err, operations.ErrBudgetExceeded) {
		p.Status, p.Provenance = retrievalTimeoutMessage, source
		return p
	}
	if errors.Is(err, operations.ErrQueueFull) {
		p.Provenance = source
		return p
	}
	p.Status, p.Provenance = "lyrics temporarily unavailable", source
	if errors.Is(err, errLyricsSourceTimeout) {
		p.Category, p.HTTPStatus, p.Status = problemTimeout, 0, lyricsRequestTimedOut
	}
	if errors.Is(err, errLyricsSourceRequest) {
		p.Category, p.HTTPStatus, p.Status = problemTransport, 0, lyricsRequestFailed
	}
	if errors.Is(err, errLyricsSourceTransient) {
		p.Category, p.HTTPStatus = problemTransient, 0
	}
	switch {
	case errors.Is(err, errLyricsMetadataUnavailable):
		p.Status, p.Category, p.HTTPStatus = "lyrics metadata unavailable", problemCoverage, 0
	case errors.Is(err, music.ErrLyricsInvalid):
		p.Category = problemInvalid
	case errors.Is(err, music.ErrLyricsUnsupported):
		p.Category = problemUnsupported
	}
	if status, ok := lyricsHTTPStatus(err); ok {
		p.HTTPStatus = status
	}
	var fallback interface{ LyricsSource() string }
	if errors.As(err, &fallback) {
		p.Provenance = fallback.LyricsSource()
	}
	if errors.Is(err, errLyricsMetadataUnavailable) {
		p.Provenance = sourceLRCLIB
	}
	return p
}

// Track metadata joins the same bounded owner as lyrics and artist pages.
func (s *Service) startTrackFlight(caller context.Context, account, uri string, observed time.Time, policy music.ReadPolicy) (*resourceFlight, error) {
	return s.acquireResourceFlight(caller, account+"|track|"+uri, operations.Policy{Budget: trackOperationBudget}, false, func(ctx context.Context, outcome *resourceOutcome) error {
		defer func() {
			// Snapshot before completion so a replacement cannot replace this read.
			found, err := s.store.GetTrackMetadata(ctx, account, []string{uri})
			if err == nil {
				outcome.track, outcome.found = found[uri]
			}
		}()
		if !s.providerIdentity(account) {
			return ErrLibraryNotConnected
		}
		found, err := s.store.GetTrackMetadata(ctx, account, []string{uri})
		if err != nil {
			return err
		}
		if current, ok := found[uri]; ok && current.CheckedAt.After(observed) {
			return nil
		}
		if _, raw := s.engine.(interface {
			FetchTrackMetadata(context.Context, []string) ([]music.Track, error)
		}); raw {
			_, err = s.resolveTrackBatchWithPolicy(ctx, []string{uri}, policy)
			return err
		}
		playlist, err := s.engine.Resolve(ctx, uri)
		if err != nil {
			return err
		}
		if len(playlist.Tracks) != 1 || playlist.Tracks[0].URI != uri {
			return music.ErrInvalidRef
		}
		if !s.providerIdentity(account) {
			return ErrLibraryNotConnected
		}
		track := music.CloneTrack(playlist.Tracks[0])
		stamp := track.MetadataCheckedAt
		if stamp.IsZero() {
			stamp = time.Now()
		}
		if current, ok := found[uri]; !ok || !stamp.Before(current.CheckedAt) {
			return s.store.PutTrackMetadata(ctx, account, []music.Track{track}, stamp)
		}
		return nil
	})
}
