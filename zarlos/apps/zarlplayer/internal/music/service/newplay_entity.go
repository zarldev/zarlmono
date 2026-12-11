package service

import (
	"context"
	"errors"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// PlayEntity resolves references before entering the serialized audio command.
func (s *Service) PlayEntity(ctx context.Context, kind music.Kind, id string, options music.PlayOptions) (music.Playback, error) {
	s.appendDiagnostic(music.LogEntry{Level: levelInfo, Component: componentPlayback, Operation: "play " + safeKind(kind), Message: "play requested"}, "")
	playback, playErr := s.playEntityResolved(ctx, kind, id, options)
	if playErr != nil {
		category := componentPlayback
		if errors.Is(playErr, music.ErrInvalidRef) {
			category = problemInvalid
		}
		s.appendDiagnostic(music.LogEntry{Level: levelError, Component: componentPlayback, Operation: "play " + safeKind(kind), Message: "playback failed"}, category)
	} else {
		s.appendDiagnostic(music.LogEntry{Level: levelInfo, Component: componentPlayback, Operation: "play " + safeKind(kind), Message: "playback started"}, "")
	}
	return playback, playErr
}

func (s *Service) playEntityResolved(ctx context.Context, kind music.Kind, id string, options music.PlayOptions) (music.Playback, error) {
	ref, err := s.identify(kind, id)
	if err != nil {
		return music.Playback{}, err
	}
	if kind != music.TRACK && kind != music.PLAYLIST && kind != music.ALBUM {
		return music.Playback{}, music.ErrUnsupported
	}
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	refs := options.Context
	if kind != music.TRACK {
		if len(refs) != 0 {
			return music.Playback{}, music.ErrInvalidRef
		}
		result, e := s.Get(ctx, kind, ref.ID, music.Query{Parts: music.Tracks})
		if e != nil {
			return music.Playback{}, e
		}
		var tracks []music.Track
		if kind == music.PLAYLIST {
			d, ok := result.Value.(music.PlaylistDetails)
			if !ok {
				return music.Playback{}, music.ErrInvalidRef
			}
			tracks = d.Playlist.Tracks
		} else {
			d, ok := result.Value.(music.Album)
			if !ok {
				return music.Playback{}, music.ErrInvalidRef
			}
			tracks = d.Tracks
		}
		if len(tracks) == 0 {
			return music.Playback{}, errors.New("no playable tracks")
		}
		index := options.Index
		if index < 0 || index >= len(tracks) {
			return music.Playback{}, errors.New("no playable track selected")
		}
		if !s.cacheIdentity(account) {
			return music.Playback{}, ErrLibraryNotConnected
		}
		if e := s.playResolved(ctx, tracks, index, account); e != nil {
			return music.Playback{}, e
		}
		return s.playComponents(account, tracks[index]), nil
	}
	if len(refs) == 0 {
		refs = []music.Ref{ref}
	}
	if options.Index < 0 || options.Index >= len(refs) {
		return music.Playback{}, errors.New("no playable track selected")
	}
	canonical := make([]music.Ref, len(refs))
	for i, candidate := range refs {
		canonical[i], err = s.identify(candidate.Kind, candidate.ID)
		if err != nil {
			return music.Playback{}, err
		}
		if canonical[i].Kind != music.TRACK {
			return music.Playback{}, music.ErrInvalidRef
		}
	}
	if canonical[options.Index] != ref {
		return music.Playback{}, music.ErrInvalidRef
	}
	resolved := make(map[string]music.Track, len(refs))
	tracks := make([]music.Track, len(refs))
	for i, candidate := range canonical {
		track, ok := resolved[candidate.ID]
		if !ok {
			result, e := s.Get(ctx, music.TRACK, candidate.ID, music.Query{Parts: music.Metadata})
			if e != nil {
				return music.Playback{}, e
			}
			d, valid := result.Value.(music.TrackDetails)
			if !valid || d.Track.URI != candidate.ID {
				return music.Playback{}, music.ErrInvalidRef
			}
			track = d.Track
			resolved[candidate.ID] = track
		}
		tracks[i] = music.CloneTrack(track)
	}
	if !s.cacheIdentity(account) {
		return music.Playback{}, ErrLibraryNotConnected
	}
	if err := s.playResolved(ctx, tracks, options.Index, account); err != nil {
		return music.Playback{}, err
	}
	return s.playComponents(account, tracks[options.Index]), nil
}

// Audio has already started. Assemble local components without admitting a metadata
// refresh, and let the existing service-owned lyrics flight do optional provider I/O.
func (s *Service) playComponents(account string, selected music.Track) music.Playback {
	uri := selected.URI
	local, err := s.Get(s.ctx, music.TRACK, uri, music.Query{Parts: music.Metadata | music.LyricsPart, Policy: music.LocalOnly})
	var details music.TrackDetails
	if err == nil {
		if d, ok := local.Value.(music.TrackDetails); ok {
			details = d
		}
	}
	if details.Track.URI == "" {
		details = music.TrackDetails{Track: music.CloneTrack(selected), Artists: append([]music.Artist(nil), selected.Artists...), Lyrics: music.LyricsComponent{State: music.Pending}}
		if selected.Album != "" || selected.AlbumURI != "" {
			details.Album = music.Album{ID: selected.AlbumURI, Name: selected.Album, Label: selected.Label, Released: selected.Released, ImageURL: selected.ImageURL}
		}
		if art, e := (music.Ref{Kind: music.ARTWORK, ID: selected.ImageURL}).Canonical(); e == nil {
			details.Artwork = music.ArtworkComponent{Ref: art, State: music.Pending}
		}
	}
	s.rememberTrack(account, details)
	lyrics := details.Lyrics
	if lyrics.State == music.Pending || lyrics.State == music.Stale && !time.Now().Before(lyrics.RetryAt) {
		// Admission is synchronous, but the flight performs all provider work off-thread.
		_, _ = s.startResourceFlight(account, uri)
	}
	return s.Snapshot()
}
