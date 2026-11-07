package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func (s *Service) savedCollectionResult(ctx context.Context, account, id string, q music.Query) (music.Result, error) {
	collections := music.Collections{ArtistState: statusDisconnected, AlbumState: statusDisconnected}
	result := music.Result{
		Value: music.CollectionDetails{Collections: collections, PlaylistProblem: &music.Problem{Status: notConnectedMessage, Category: statusDisconnected, Provenance: operationSavedPlaylists}},
		State: music.ReadState{Layer: music.Local, State: music.Unavailable},
	}
	if account == "" {
		return result, nil
	}
	completion := s.operations.Changes() // Subscribe before either resolver starts work.
	lists, listErr := s.resolveLibrary(ctx)
	collections, savedErr := s.resolveSavedCollections(ctx)
	result.Value = music.CollectionDetails{Playlists: lists, Collections: collections}
	result.State.State = music.Ready
	result.State.Parts = music.Metadata
	if listErr == nil {
		result.State.Parts |= music.Tracks
	}
	if listErr != nil {
		problem := &music.Problem{Status: "saved playlists unavailable", Category: componentProvider, Provenance: operationSavedPlaylists}
		switch {
		case errors.Is(listErr, ErrLibraryNotConnected):
			problem.Status, problem.Category = notConnectedMessage, statusDisconnected
			result.State.State = music.Unavailable
		case errors.Is(listErr, ErrLibraryLoading):
			problem.Status, problem.Category = "loading saved playlists…", "pending"
			result.State.State = music.Pending
		default:
			if len(lists) != 0 {
				result.State.State = music.Stale
			} else {
				result.State.State = music.Unavailable
			}
		}
		result.Value = music.CollectionDetails{Playlists: lists, Collections: collections, PlaylistProblem: problem}
		result.State.RefreshProblem = problem
	}
	if savedErr != nil {
		if result.State.State == music.Ready {
			if len(lists) != 0 || len(collections.Artists) != 0 || len(collections.Albums) != 0 {
				result.State.State = music.Stale
			} else {
				result.State.State = music.Unavailable
			}
		}
		result.State.RefreshProblem = albumRefreshProblem(savedErr, time.Time{})
	}
	if result.State.State == music.Ready && (strings.HasPrefix(collections.ArtistState, "error:") || strings.HasPrefix(collections.AlbumState, "error:") || strings.HasPrefix(collections.ArtistState, "authorization required") || strings.HasPrefix(collections.AlbumState, "authorization required")) {
		result.State.State = music.Unavailable
		if len(lists) != 0 || len(collections.Artists) != 0 || len(collections.Albums) != 0 {
			result.State.State = music.Stale
		}
		result.State.RefreshProblem = &music.Problem{Status: "saved collection refresh unavailable", Category: componentProvider, Provenance: operationSavedLibrary}
	}
	if collections.ArtistState == statusLoading || collections.AlbumState == statusLoading {
		result.State.State = music.Pending
	}
	if result.State.State == music.Pending {
		result.Updated = completion
	}
	if result.State.State == music.Ready && (collections.ArtistState == statusReady || collections.ArtistState == statusEmpty) && (collections.AlbumState == statusReady || collections.AlbumState == statusEmpty) {
		result.State.NextCheck = time.Now().Add(30 * time.Minute)
		s.rememberResult(account, music.COLLECTION, id, q, result)
	}
	return result, nil
}
