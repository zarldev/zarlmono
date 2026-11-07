package service

import (
	"context"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func (s *Service) localSearch(ctx context.Context, account, id string, q music.Query) (music.Result, error) {
	result := music.Result{
		Value: music.CollectionDetails{Tracks: []music.Track{}},
		State: music.ReadState{Layer: music.Local, State: music.Ready, Parts: music.Metadata},
	}
	if account == "" {
		result.State.State = music.Unavailable
		result.State.RefreshProblem = &music.Problem{Status: notConnectedMessage, Category: statusDisconnected}
		return result, nil
	}
	lists, err := s.store.List(ctx, account)
	if err != nil {
		return music.Result{}, err
	}
	catalog, _, err := s.store.Catalog(ctx, account)
	if err != nil {
		return music.Result{}, err
	}
	seen := make(map[string]bool)
	matches := music.CollectionDetails{Tracks: []music.Track{}}
	needle := strings.ToLower(strings.TrimSpace(q.Search))
	for _, p := range append(lists, catalog...) {
		for _, t := range p.Tracks {
			if err := ctx.Err(); err != nil {
				return music.Result{}, err
			}
			if !seen[t.URI] && strings.Contains(strings.ToLower(t.Title+" "+t.Artist+" "+t.Album), needle) {
				matches.Tracks = append(matches.Tracks, t)
				seen[t.URI] = true
				if len(matches.Tracks) == 200 {
					result.Value = matches
					result.State.NextCheck = time.Now().Add(30 * time.Second)
					s.rememberResult(account, music.COLLECTION, id, q, result)
					return result, nil
				}
			}
		}
	}
	result.Value = matches
	result.State.NextCheck = time.Now().Add(30 * time.Second)
	s.rememberResult(account, music.COLLECTION, id, q, result)
	return result, nil
}
