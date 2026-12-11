package service

import (
	"context"
	"errors"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

// cachedLyricsComponent reads a fresh canonical Get memo before the durable projection.
// External store writes become visible at the memo deadline or through Revalidate.
func (s *Service) cachedLyricsComponent(ctx context.Context, account, uri string) (music.LyricsComponent, error) {
	if r, ok := s.tryResult(account, music.LYRICS, uri, music.Query{Parts: music.LyricsPart}); ok {
		if c, ok := r.Value.(music.LyricsDetails); ok {
			return c.LyricsComponent, nil
		}
	}
	return s.loadLyricsComponent(ctx, account, uri)
}

// loadLyricsComponent projects durable source records without provider I/O.
func (s *Service) loadLyricsComponent(ctx context.Context, account, uri string) (music.LyricsComponent, error) {
	native, _, err := s.store.GetLyrics(ctx, account, uri)
	if err != nil {
		return music.LyricsComponent{}, err
	}
	allow, found, err := s.store.LyricsFallbackSetting(ctx, account)
	if err != nil {
		return music.LyricsComponent{}, err
	}
	var fallback library.LyricsRecord
	if !found || allow {
		fallback, _, err = s.store.GetSourceLyrics(ctx, account, uri, sourceLRCLIB)
		if err != nil {
			return music.LyricsComponent{}, err
		}
		if s.LyricsFallbackAvailable() {
			effective, gateErr := s.effectiveLRCLIBRecord(ctx, uri, fallback)
			if gateErr == nil {
				fallback = effective
			} else {
				if err := s.cachedLyricsReadGuard(ctx, account); err != nil {
					return music.LyricsComponent{}, err
				}
				// Optional cooldown storage must not hide usable native/local
				// lyrics. The actual fallback wire path still fails closed.
				s.appendDiagnostic(music.LogEntry{Level: levelWarning, Component: sourceLRCLIB, Operation: operationGetLyrics, Message: "cooldown state unavailable; fallback requests blocked", Layer: music.Local}, componentProvider)
			}
		}
	}
	now := time.Now()
	valid := func(r library.LyricsRecord) bool {
		return !r.CheckedAt.IsZero() && r.Document.TrackURI == uri && (len(r.Document.Lines) != 0 || r.Document.Instrumental)
	}
	c := music.LyricsComponent{State: music.Pending}
	chosen, source := native, s.providerID()
	// A fresh fallback outranks an expired native document, but never a fresh native one.
	if valid(fallback) && (!valid(native) || now.After(native.CheckedAt.Add(24*time.Hour)) && now.Before(fallback.CheckedAt.Add(24*time.Hour))) {
		chosen, source = fallback, sourceLRCLIB
	} else if !valid(native) && valid(fallback) {
		chosen, source = fallback, sourceLRCLIB
	}
	if valid(chosen) {
		c.Document = copyLyrics(chosen.Document)
		c.Document.Source, c.Source = source, source
		c.Document.Cached = true
		c.CheckedAt, c.RetryAt = chosen.CheckedAt, chosen.RetryAt
		c.State = music.Stale
		if now.Before(chosen.CheckedAt.Add(24 * time.Hour)) {
			c.State = music.Ready
		}
		if chosen.Outcome != "" && chosen.Outcome != statusSuccess && now.Before(chosen.RetryAt) {
			c.State = music.Stale
			c.Problem = lyricsComponentProblem(chosen, source)
			c.Document.RefreshError = lyricsWarning(chosen)
			if c.State == music.Stale && source == s.providerID() && s.LyricsFallbackAvailable() && (!found || allow) && eligibleLyricsFallback(lyricsRecordError(native)) {
				if fallback.RetryAt.After(now) {
					c.Problem = lyricsComponentProblem(fallback, sourceLRCLIB)
					c.Document.RefreshError = lyricsWarning(fallback)
					c.RetryAt = fallback.RetryAt
				} else if now.After(chosen.CheckedAt.Add(24 * time.Hour)) {
					c.RetryAt = time.Time{} // preserve stale text while trying the alternative
				}
			}
		}
	} else {
		failed := native
		_, _, nativeDue := sourceLyricsRecord(native, s.providerID(), uri)
		_, nativeCapable := s.engine.(lyricsAccess)
		// A missing lyrics capability cannot become due by retrying a flight.
		fallbackEligible := (eligibleLyricsFallback(lyricsRecordError(native)) || !nativeCapable) && s.LyricsFallbackAvailable() && (!found || allow)
		if fallbackEligible && nativeDue && nativeCapable {
			return c, nil // native gets the first attempt, regardless of fallback cooldown
		}
		if fallback.RetryAt.After(now) && fallbackEligible {
			failed, source = fallback, sourceLRCLIB
		} else if native.RetryAt.After(now) && fallbackEligible {
			// The alternative has no active negative record: keep the plan pending.
			c.Problem = lyricsComponentProblem(native, source)
			return c, nil
		}
		if failed.Outcome != "" && failed.Outcome != statusSuccess && now.Before(failed.RetryAt) {
			c.State, c.RetryAt, c.Source = music.Unavailable, failed.RetryAt, source
			if source == sourceLRCLIB && native.RetryAt.After(now) && native.RetryAt.Before(c.RetryAt) {
				c.RetryAt = native.RetryAt
			}
			c.Problem = lyricsComponentProblem(failed, source)
			if found && !allow && eligibleLyricsFallback(lyricsRecordError(native)) {
				c.Problem.Status = "Spotify lyrics unavailable; LRCLIB disabled"
				c.Problem.Category = statusDisabled
			}
		}
	}
	if err := s.applyLyricsOffset(ctx, account, uri, &c); err != nil {
		return music.LyricsComponent{}, err
	}
	return c, nil
}

func lyricsComponentProblem(r library.LyricsRecord, source string) *music.Problem {
	category := componentProvider
	switch r.Outcome {
	case problemInvalid:
		category = problemInvalid
	case problemUnsupported:
		category = problemUnsupported
	}
	status := "lyrics temporarily unavailable"
	if r.Outcome == problemTransient {
		category = problemTransient
		if r.FailureKind == problemTimeout {
			category, status = problemTimeout, lyricsRequestTimedOut
		}
		if r.FailureKind == operationRequest {
			category, status = problemTransport, lyricsRequestFailed
		}
	}
	return &music.Problem{Status: status, Category: category, Provenance: source, HTTPStatus: r.Status, RetryAt: r.RetryAt}
}

func (s *Service) getTrackResource(caller context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	ref, err := s.identify(kind, id)
	if err != nil {
		return music.Result{}, err
	}
	if q.Policy > music.Revalidate || q.Parts & ^(music.Metadata|music.LyricsPart|music.ArtworkPart) != 0 {
		return music.Result{}, errors.New("invalid track query")
	}
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return music.Result{}, err
	}
	defer release()
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return music.Result{}, err
	}
	if s.ctx.Err() != nil {
		return music.Result{}, context.Canceled
	}
	if account == "" || !s.cacheIdentity(account) {
		return music.Result{}, ErrLibraryNotConnected
	}
	result, resultErr := s.getTrackResourceForAccount(ctx, account, ref, q)
	if err := ctx.Err(); err != nil {
		return music.Result{}, err
	}
	if s.ctx.Err() != nil {
		return music.Result{}, context.Canceled
	}
	if !s.cacheIdentity(account) {
		return music.Result{}, ErrLibraryNotConnected
	}
	return result, resultErr
}

func (s *Service) getTrackResourceForAccount(ctx context.Context, account string, ref music.Ref, q music.Query) (music.Result, error) {
	var result music.Result
	var err error
	kind := ref.Kind
	if r, ok := s.tryResult(account, kind, ref.ID, q); ok {
		return r, nil
	}
	lyrics := music.LyricsComponent{State: music.Pending}
	// A metadata-only TRACK request has no lyrics coverage to assemble.
	readLyrics := kind == music.LYRICS || q.Parts == 0 || q.Parts&music.LyricsPart != 0
	if readLyrics {
		if q.Policy == music.Revalidate {
			lyrics, err = s.loadLyricsComponent(ctx, account, ref.ID)
		} else {
			lyrics, err = s.cachedLyricsComponent(ctx, account, ref.ID)
		}
		if err != nil {
			return result, err
		}
	}
	refreshLyrics := (kind == music.LYRICS || q.Parts&music.LyricsPart != 0) && q.Policy != music.LocalOnly && (lyrics.State == music.Pending || lyrics.State == music.Stale && !time.Now().Before(lyrics.RetryAt) || lyrics.State == music.Unavailable && !time.Now().Before(lyrics.RetryAt))
	if kind == music.LYRICS {
		return s.getLyricsResource(ctx, account, ref.ID, q, lyrics, refreshLyrics)
	}
	return s.getTrackMetadataResource(ctx, account, ref.ID, q, lyrics, refreshLyrics)
}

// getLyricsResource assembles the requested lyrics result from the shared flight.
func (s *Service) getLyricsResource(ctx context.Context, account, id string, q music.Query, lyrics music.LyricsComponent, refreshLyrics bool) (music.Result, error) {
	var result music.Result
	var err error
	var invalidFetch bool
	if refreshLyrics {
		flight, e := s.startResourceFlight(account, id, ctx)
		if e != nil {
			if errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
				return result, e
			}
			lyrics.State, lyrics.Problem = music.Unavailable, lyricsFetchProblem(e, "")
			lyrics.RetryAt = lyrics.Problem.RetryAt
		} else {
			defer flight.Release()
			if lyrics.State == music.Pending || lyrics.State == music.Unavailable {
				if err := flight.Wait(ctx); err != nil && ctx.Err() != nil {
					return result, ctx.Err()
				}
				if errors.Is(flight.Err(), context.Canceled) {
					return result, flight.Err()
				}
				if err := ctx.Err(); err != nil {
					return result, err
				}
				if s.ctx.Err() != nil {
					return result, context.Canceled
				}
				invalidFetch = errors.Is(flight.Err(), music.ErrLyricsInvalid)
				// Completion, not the resource key or mutable memo, owns this projection.
				lyrics = flight.Snapshot().Lyrics
				if lyrics.State == "" {
					lyrics, err = s.loadLyricsComponent(ctx, account, id)
					if err != nil {
						return result, err
					}
				}
				if flight.Err() != nil && (lyrics.State == music.Pending || errors.Is(flight.Err(), operations.ErrBudgetExceeded) && lyrics.State != music.Ready) {
					lyrics = music.LyricsComponent{State: music.Unavailable, Problem: lyricsFetchProblem(flight.Err(), "")}
					lyrics.RetryAt = lyrics.Problem.RetryAt
				}
			} else {
				flight.Retain() // stale-while-revalidate owns background work.
				result.Updated = flight.Done()
				if lyrics.State == music.Stale && lyrics.Problem == nil {
					lyrics.Document.RefreshError = "lyrics refresh pending"
				}
			}
		}
	}
	if lyrics.State == music.Unavailable && !invalidFetch && lyrics.Problem == nil {
		if durable, e := s.loadLyricsComponent(ctx, account, id); e == nil && durable.State == music.Unavailable && durable.Problem != nil {
			lyrics = durable
		}
	}
	result.Value = music.LyricsDetails{LyricsComponent: lyrics}
	result.State = music.ReadState{Layer: music.Local, State: lyrics.State, VerifiedAt: lyrics.CheckedAt, RefreshProblem: lyrics.Problem}
	if lyrics.State == music.Ready && !lyrics.Document.Cached {
		result.State.Layer = music.Provider
	}
	if lyrics.State == music.Ready || lyrics.State == music.Unavailable && time.Now().Before(lyrics.RetryAt) || lyrics.State == music.Stale && time.Now().Before(lyrics.RetryAt) {
		result.State.Parts = music.LyricsPart
		result.State.NextCheck = lyrics.CheckedAt.Add(24 * time.Hour)
		if lyrics.State != music.Ready {
			result.State.NextCheck = lyrics.RetryAt
		}
		if result.Updated == nil && !invalidFetch {
			s.rememberResult(account, music.LYRICS, id, q, result)
		}
	}
	return result, nil
}

// getTrackMetadataResource resolves metadata and optionally starts a lyrics refresh.
func (s *Service) getTrackMetadataResource(ctx context.Context, account, id string, q music.Query, lyrics music.LyricsComponent, refreshLyrics bool) (music.Result, error) {
	var result music.Result
	found, err := s.store.GetTrackMetadata(ctx, account, []string{id})
	if err != nil {
		return result, err
	}
	cached, ok := found[id]
	var refreshProblem *music.Problem
	if !ok || cached.CheckedAt.IsZero() || time.Since(cached.CheckedAt) >= 7*24*time.Hour || q.Policy == music.Revalidate {
		if q.Policy == music.LocalOnly {
			if !ok {
				return result, library.ErrNotFound
			}
		} else {
			flight, e := s.startTrackFlight(ctx, account, id, cached.CheckedAt, q.Policy)
			if e != nil {
				if !ok {
					return result, e
				}
				refreshProblem = albumRefreshProblem(e, time.Time{})
			}
			if e == nil {
				defer flight.Release()
				if err := flight.Wait(ctx); err != nil && ctx.Err() != nil {
					return result, ctx.Err()
				}
				if flight.Err() != nil && !ok {
					return result, flight.Err()
				}
				if flight.Err() != nil {
					refreshProblem = albumRefreshProblem(flight.Err(), time.Time{})
				}
				completion := flight.Snapshot()
				if completion.Found {
					cached, ok = completion.Track, true
				} else if flight.Err() == nil {
					found, err = s.store.GetTrackMetadata(ctx, account, []string{id})
					if err != nil {
						return result, err
					}
					cached, ok = found[id]
				}
				if !ok {
					return result, library.ErrNotFound
				}
			}
		}
	}
	track := music.CloneTrack(cached.Track)
	details := music.TrackDetails{Track: track, Artists: append([]music.Artist(nil), track.Artists...), Lyrics: lyrics}
	if track.Album != "" || track.AlbumURI != "" {
		details.Album = music.Album{ID: track.AlbumURI, Name: track.Album, Label: track.Label, Released: track.Released, ImageURL: track.ImageURL}
	}
	if track.ImageURL != "" {
		if art, e := (music.Ref{Kind: music.ARTWORK, ID: track.ImageURL}).Canonical(); e == nil && assets.ValidURL(art.ID) {
			details.Artwork = music.ArtworkComponent{Ref: art, State: music.Pending}
		}
	}
	state := music.ReadState{Layer: music.Local, State: music.Ready, VerifiedAt: cached.CheckedAt, NextCheck: cached.CheckedAt.Add(trackMetadataTTL), Parts: music.Metadata, RefreshProblem: refreshProblem}
	if cached.CheckedAt.IsZero() || time.Since(cached.CheckedAt) >= 7*24*time.Hour || refreshProblem != nil {
		state.State = music.Stale
	}
	if refreshProblem != nil && refreshProblem.RetryAt.After(time.Now()) {
		state.NextCheck = refreshProblem.RetryAt
	}
	if q.Parts&music.LyricsPart != 0 && refreshLyrics {
		flight, e := s.startResourceFlight(account, id, ctx)
		if e == nil {
			flight.Retain() // optional TRACK lyrics are returned as Updated.
			result.Updated = flight.Done()
			flight.Release()
		} else {
			details.Lyrics.State = music.Unavailable
			details.Lyrics.Problem = lyricsFetchProblem(e, "")
			details.Lyrics.RetryAt = details.Lyrics.Problem.RetryAt
		}
	}
	if err := ctx.Err(); err != nil {
		return music.Result{}, err
	}
	s.rememberTrack(account, details)
	result.Value, result.State = details.Clone(), state
	if q.Parts&music.LyricsPart != 0 && (details.Lyrics.State == music.Ready || details.Lyrics.State == music.Unavailable && time.Now().Before(details.Lyrics.RetryAt)) {
		result.State.Parts |= music.LyricsPart
		deadline := details.Lyrics.CheckedAt.Add(24 * time.Hour)
		if details.Lyrics.State == music.Unavailable {
			deadline = details.Lyrics.RetryAt
		}
		if deadline.Before(result.State.NextCheck) {
			result.State.NextCheck = deadline
		}
	}
	if result.Updated == nil && result.State.State == music.Ready && q.Parts & ^result.State.Parts == 0 {
		s.rememberResult(account, music.TRACK, id, q, result)
	}
	return result, nil
}
