package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"os"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

func albumRefreshProblem(err error, retry time.Time) *music.Problem {
	return RefreshProblem(err, retry)
}

// RefreshProblem projects a read failure into safe, structured diagnostics.
// Provider bodies and arbitrary operation names are never copied into display
// text; absolute retry deadlines and cancellation identities retain their meaning.
func RefreshProblem(err error, retry time.Time) *music.Problem {
	p := &music.Problem{Status: statusRefreshUnavailable, Category: componentProvider, Provenance: operationAlbumProvider, RetryAt: retry}
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		p.Category = statusCanceled
	case errors.Is(err, operations.ErrBudgetExceeded):
		p.Category = problemTimeout
	case errors.Is(err, library.ErrNotFound):
		p.Category = problemNotFound
	case errors.Is(err, ErrLibraryNotConnected):
		p.Category = problemIdentity
	}
	var timeout *RetrievalTimeoutError
	switch {
	case errors.As(err, &timeout):
		p.Category, p.Status, p.HTTPStatus, p.RetryAt = problemTimeout, retrievalTimeoutMessage, 0, timeout.RetryAt
	case errors.Is(err, operations.ErrQueueFull):
		p.Category, p.Status, p.HTTPStatus, p.RetryAt = "capacity", "retrieval queue is busy", 0, time.Now().Add(time.Second)
	case errors.Is(err, operations.ErrBudgetExceeded):
		p.Status, p.HTTPStatus = retrievalTimeoutMessage, 0
	}
	var httpErr *music.ProviderHTTPError
	if errors.As(err, &httpErr) && httpErr != nil {
		if httpErr.Status >= 100 && httpErr.Status <= 599 {
			p.HTTPStatus = httpErr.Status
		}
		if !httpErr.RetryAt.IsZero() {
			p.RetryAt = httpErr.RetryAt
		}
		p.FromCooldown, p.RetryAfterPresent = httpErr.FromCooldown, httpErr.RetryAfterPresent
		switch httpErr.Operation {
		case "artist albums", "saved albums", "followed artists", "Spotify Web API", "catalog search":
			p.Operation = httpErr.Operation
		}
	} else {
		var coded interface{ HTTPStatusCode() int }
		if errors.As(err, &coded) && coded.HTTPStatusCode() >= 100 && coded.HTTPStatusCode() <= 599 {
			p.HTTPStatus = coded.HTTPStatusCode()
		}
	}
	return p
}

func validAlbumImage(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == problemHTTP) && u.Host != ""
}
func albumResult(p music.Playlist, layer music.Layer) music.Result {
	a := music.Album{ID: p.ID, Name: p.Name, Label: p.Label, Released: p.Released, ImageURL: p.ImageURL, Tracks: music.CloneTracks(p.Tracks)}
	// These tracks belong to the requested album ID through their store context.
	for _, t := range a.Tracks {
		if a.Label == "" {
			a.Label = t.Label
		}
		if a.Released == "" {
			a.Released = t.Released
		}
		if !validAlbumImage(a.ImageURL) && validAlbumImage(t.ImageURL) {
			a.ImageURL = t.ImageURL
		}
	}
	// Album summary metadata is a derived view. A verified track object is
	// preferable to stale summary fields, without changing context FetchedAt.
	var newest music.Track
	for _, t := range a.Tracks {
		if t.MetadataCheckedAt.After(newest.MetadataCheckedAt) {
			newest = t
		}
	}
	if !newest.MetadataCheckedAt.IsZero() {
		if newest.Label != "" {
			a.Label = newest.Label
		}
		if newest.Released != "" {
			a.Released = newest.Released
		}
		if validAlbumImage(newest.ImageURL) {
			a.ImageURL = newest.ImageURL
		}
	}
	state := music.ReadState{Layer: layer, State: music.Ready, VerifiedAt: p.FetchedAt, NextCheck: p.NextCheck, Parts: music.Metadata | music.Tracks}
	if p.RefreshError != "" {
		state.State = music.Stale
		state.RefreshProblem = &music.Problem{Status: statusRefreshUnavailable, Category: componentProvider, Provenance: operationAlbumProvider}
	}
	return music.Result{Value: a, State: state}
}
func cloneSavedItems(items []music.SavedItem) []music.SavedItem {
	out := append([]music.SavedItem(nil), items...)
	for i := range out {
		out[i].ArtistIDs = append([]string(nil), items[i].ArtistIDs...)
	}
	return out
}

func cloneResult(r music.Result) music.Result {
	switch v := r.Value.(type) {
	case music.CatalogPage:
		r.Value = music.CloneCatalogPage(v)
	case music.PlaybackSelection:
		r.Value = v.Clone()
	case music.Album:
		v.Tracks = music.CloneTracks(v.Tracks)
		r.Value = v
	case music.TrackDetails:
		r.Value = v.Clone()
	case music.ArtistDetails:
		v.Albums.Albums = cloneSavedItems(v.Albums.Albums)
		r.Value = v
	case music.PlaylistDetails:
		v.Playlist.Tracks = music.CloneTracks(v.Playlist.Tracks)
		r.Value = v
	case music.CollectionDetails:
		v.Tracks = music.CloneTracks(v.Tracks)
		v.Playlists = append([]music.Playlist(nil), v.Playlists...)
		for i := range v.Playlists {
			v.Playlists[i].Tracks = music.CloneTracks(v.Playlists[i].Tracks)
		}
		v.Collections.Artists = cloneSavedItems(v.Collections.Artists)
		v.Collections.Albums = cloneSavedItems(v.Collections.Albums)
		if v.PlaylistProblem != nil {
			p := *v.PlaylistProblem
			v.PlaylistProblem = &p
		}
		r.Value = v
	case music.LyricsDetails:
		v.Document.Lines = append([]music.LyricLine(nil), v.Document.Lines...)
		if v.Problem != nil {
			p := *v.Problem
			v.Problem = &p
		}
		r.Value = v
	}
	if r.Artwork != nil {
		component := r.Artwork.Clone()
		r.Artwork = &component
	}
	if r.State.RefreshProblem != nil {
		p := *r.State.RefreshProblem
		r.State.RefreshProblem = &p
	}
	r.Updated = nil
	return r
}

// Parts describe coverage rather than identity.
func resultKey(account string, kind music.Kind, id string, q music.Query) string {
	return fmt.Sprintf("%s|%s|%s|%d|%s", account, kind, id, q.Offset, q.Search)
}

func (s *Service) tryResult(account string, kind music.Kind, id string, q music.Query) (music.Result, bool) {
	if q.Policy == music.Revalidate {
		return music.Result{}, false
	}
	r, ok := s.recallResult(resultKey(account, kind, id, q))
	if !ok || r.State.Parts&q.Parts != q.Parts || r.State.State == music.Pending || r.State.State == music.Partial {
		return music.Result{}, false
	}
	now := time.Now()
	fresh := !r.State.NextCheck.IsZero() && now.Before(r.State.NextCheck)
	if !fresh && r.State.State == music.Stale && r.State.RefreshProblem != nil {
		fresh = now.Before(r.State.RefreshProblem.RetryAt)
	}
	if !fresh {
		return music.Result{}, false
	}
	r.State.Layer = music.Memory
	if v, ok := r.Value.(music.LyricsDetails); ok {
		v.Document.Cached = v.Document.Cached || v.State == music.Ready || v.State == music.Stale
		r.Value = v
	}
	return r, true
}

func (s *Service) rememberResult(account string, kind music.Kind, id string, q music.Query, r music.Result) {
	if kind == music.ARTWORK || r.Value == nil || r.State.State == music.Pending || r.State.State == music.Partial || r.State.NextCheck.IsZero() && r.State.VerifiedAt.IsZero() {
		return
	}
	// Binary artwork belongs exclusively to the asset store, not the metadata memo.
	if r.Artwork != nil {
		r.Artwork = nil
		r.State.Parts &^= music.ArtworkPart
	}
	s.albumMu.Lock()
	defer s.albumMu.Unlock()
	s.resourceRememberLocked(resultKey(account, kind, id, q), r)
}

func (s *Service) invalidateResult(account string, kind music.Kind, id string) {
	s.albumMu.Lock()
	defer s.albumMu.Unlock()
	prefix := account + "|" + string(kind) + "|" + id + "|"
	for k := range s.resourceResults {
		if strings.HasPrefix(k, prefix) {
			delete(s.resourceResults, k)
		}
	}
	order := s.resourceOrder[:0]
	for _, k := range s.resourceOrder {
		if _, ok := s.resourceResults[k]; ok {
			order = append(order, k)
		}
	}
	s.resourceOrder = order
}
func (s *Service) resourceRememberLocked(key string, r music.Result) {
	if s.resourceResults == nil {
		s.resourceResults = make(map[string]music.Result)
	}
	for i, k := range s.resourceOrder {
		if k == key {
			s.resourceOrder = append(s.resourceOrder[:i], s.resourceOrder[i+1:]...)
			break
		}
	}
	s.resourceOrder = append(s.resourceOrder, key)
	s.resourceResults[key] = cloneResult(r)
	for len(s.resourceOrder) > lyricsMaxEntries || resultMemoBytes(s.resourceResults) > lyricsMaxBytes {
		old := s.resourceOrder[0]
		s.resourceOrder = s.resourceOrder[1:]
		delete(s.resourceResults, old)
	}
}
func (s *Service) recallResult(key string) (music.Result, bool) {
	s.albumMu.Lock()
	defer s.albumMu.Unlock()
	r, ok := s.resourceResults[key]
	return cloneResult(r), ok
}

// Get owns album projection, local reads and admission; unsupported kinds never fabricate entities.
func (s *Service) Get(caller context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.LOGS {
		return s.getLogs(caller, id, q)
	}
	requested := q
	projectArtwork := q.Parts&music.ArtworkPart != 0 && (kind == music.ALBUM || kind == music.ARTIST || kind == music.PLAYLIST || kind == music.TRACK)
	if projectArtwork {
		q.Parts &^= music.ArtworkPart
		if q.Parts == 0 {
			q.Parts = music.Metadata
		}
	}
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	result, resultErr := s.getResult(caller, kind, id, q)
	if projectArtwork && resultErr == nil && result.Value != nil {
		if err := caller.Err(); err != nil {
			result, resultErr = music.Result{}, err
		} else if account == "" || !s.cacheIdentity(account) {
			result, resultErr = music.Result{}, ErrLibraryNotConnected
		} else {
			s.projectEntityArtwork(caller, requested, &result)
			if err := caller.Err(); err != nil {
				result, resultErr = music.Result{}, err
			} else if !s.cacheIdentity(account) {
				result, resultErr = music.Result{}, ErrLibraryNotConnected
			}
		}
	}
	// A local artwork cache probe is expected to miss until another reader
	// populates it; real provider errors still reach diagnostics.
	if kind != music.ARTWORK || q.Policy != music.LocalOnly || !os.IsNotExist(resultErr) {
		s.recordGet(kind, result, resultErr)
	}
	return result, resultErr
}

func (s *Service) getResult(caller context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.ARTWORK {
		return s.getArtwork(caller, id, q)
	}
	if kind == music.TRACK || kind == music.LYRICS {
		return s.getTrackResource(caller, kind, id, q)
	}
	if kind == music.ARTIST || kind == music.PLAYLIST || kind == music.COLLECTION {
		return s.getOtherResource(caller, kind, id, q)
	}
	if kind != music.ALBUM {
		return music.Result{}, music.ErrUnsupported
	}
	return s.getAlbumResource(caller, kind, id, q)
}

// getAlbumResource resolves local coverage and provider refresh for an album.
func (s *Service) getAlbumResource(caller context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	ref, err := s.identify(kind, id)
	if err != nil {
		return music.Result{}, err
	}
	if q.Policy > music.Revalidate || q.Parts & ^(music.Metadata|music.Tracks) != 0 {
		return music.Result{}, errors.New("invalid album query")
	}
	if q.Parts == 0 {
		q.Parts = music.Metadata
	}
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return music.Result{}, err
	}
	defer release()
	s.mu.Lock()
	account, coord := s.account, s.coordinator
	s.mu.Unlock()
	if account == "" || !s.cacheIdentity(account) {
		return music.Result{}, ErrLibraryNotConnected
	}
	result, resultErr := s.getAlbumResourceForAccount(ctx, account, coord, kind, ref.ID, q)
	if resultErr == nil && s.cacheIdentity(account) {
		s.prepareArtworkForResult(result, q)
	}
	if !s.cacheIdentity(account) {
		return music.Result{}, ErrLibraryNotConnected
	}
	return result, resultErr
}

func (s *Service) getAlbumResourceForAccount(ctx context.Context, account string, coord *library.Coordinator, kind music.Kind, id string, q music.Query) (music.Result, error) {
	var result music.Result
	ref := music.Ref{Kind: kind, ID: id}
	if r, ok := s.tryResult(account, kind, ref.ID, q); ok {
		return r, nil
	}
	p, err := s.store.Get(ctx, account, ref.ID)
	full := err == nil
	if err != nil && !errors.Is(err, library.ErrNotFound) {
		return result, err
	}
	var local music.Result
	if full {
		p.Tracks, err = s.projectLocalTracks(ctx, account, p.Tracks)
		if err != nil {
			return result, err
		}
		local = albumResult(p, music.Local)
	} else {
		item, found, e := s.store.AlbumSummary(ctx, account, ref.ID)
		if e != nil {
			return result, e
		}
		if found {
			local = music.Result{Value: music.Album{ID: ref.ID, Name: item.Name, Label: item.Label, Released: item.Released, ImageURL: item.ImageURL}, State: music.ReadState{Layer: music.Local, State: music.Partial, Parts: music.Metadata, NextCheck: time.Now().Add(5 * time.Minute)}}
		}
	}
	if local.Value != nil && (q.Policy == music.LocalOnly || !full && q.Parts&music.Tracks == 0 && q.Policy == music.PreferLocal || full && q.Policy == music.PreferLocal && time.Now().Before(p.NextCheck)) {
		if q.Parts&^local.State.Parts != 0 {
			local.State.State = music.Partial
			local.State.RefreshProblem = &music.Problem{Status: "requested parts not cached", Category: problemCoverage, Provenance: "local album"}
		} else {
			s.rememberResult(account, kind, ref.ID, q, local)
		}
		return cloneResult(local), nil
	}
	if q.Policy == music.LocalOnly {
		return result, library.ErrNotFound
	}
	if !s.providerIdentity(account) || coord == nil {
		if local.Value != nil {
			local.State.RefreshProblem = &music.Problem{Status: "provider unavailable", Provenance: operationAlbumProvider}
			return local, nil
		}
		return result, ErrLibraryNotConnected
	}
	resolved, e := coord.Open(ctx, ref.ID, q.Policy == music.Revalidate)
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if !s.cacheIdentity(account) || !s.providerIdentity(account) {
		return result, ErrLibraryNotConnected
	}
	if e != nil {
		if local.Value != nil {
			local.State.State = music.Stale
			local.State.RefreshProblem = albumRefreshProblem(e, time.Time{})
			return local, nil
		}
		return result, e
	}
	resolved.Tracks, err = s.projectLocalTracks(ctx, account, resolved.Tracks)
	if err != nil {
		return result, err
	}
	r := albumResult(resolved, music.Provider)
	if resolved.Status == "cached" || resolved.Status == statusRefreshing || resolved.RefreshError != "" {
		r.State.Layer = music.Local
	}
	if resolved.Status == statusRefreshing {
		r.State.State = music.Pending
		r.Updated = coord.Updated(ref.ID)
	} else if resolved.RefreshError != "" {
		r.State.State = music.Stale
		retry, failure := coord.Failure(ref.ID)
		r.State.RefreshProblem = albumRefreshProblem(failure, retry)
	}
	if q.Parts&music.Tracks != 0 && r.State.Parts&music.Tracks == 0 {
		return result, library.ErrNotFound
	}
	if r.State.State != music.Pending && r.State.State != music.Stale {
		s.rememberResult(account, kind, ref.ID, q, r)
	}
	return r, nil
}

// projectEntityArtwork resolves the selected entity's own URL through the
// normative asset owner, without caching its binary bytes in the metadata memo.
func (s *Service) projectEntityArtwork(ctx context.Context, q music.Query, result *music.Result) {
	var raw string
	switch v := result.Value.(type) {
	case music.Album:
		raw = v.ImageURL
	case music.ArtistDetails:
		raw = v.Artist.ImageURL
	case music.PlaylistDetails:
		raw = v.Playlist.ImageURL
	case music.TrackDetails:
		raw = v.Track.ImageURL
	}
	component := music.ArtworkComponent{State: music.Unavailable, Problem: &music.Problem{Status: "artwork unavailable", Category: problemNotFound, Provenance: componentArtwork}}
	ref, refErr := (music.Ref{Kind: music.ARTWORK, ID: raw}).Canonical()
	_, localAssets := s.engine.(music.LocalArtworkProvider)
	if refErr != nil && localAssets && raw != "" {
		ref = music.Ref{Kind: music.ARTWORK, ID: raw}
	}
	if (refErr == nil && validAlbumImage(ref.ID)) || (localAssets && raw != "") {
		component.Ref = ref
		asset, err := s.getArtwork(ctx, ref.ID, music.Query{Policy: q.Policy})
		if err == nil {
			image, ok := asset.Value.(music.Artwork)
			if !ok {
				result.Artwork = &component
				return
			}
			component.Asset, component.State, component.CheckedAt, component.Problem = &image, music.Ready, asset.State.VerifiedAt, asset.State.RefreshProblem
		} else {
			component.CheckedAt = time.Now()
			component.Problem.Category = componentProvider
			if q.Policy == music.LocalOnly && errors.Is(err, os.ErrNotExist) {
				component.Problem.Category = problemCoverage
			}
		}
	}
	component = component.Clone()
	result.Artwork = &component
	result.State.Parts |= music.ArtworkPart
	if v, ok := result.Value.(music.TrackDetails); ok {
		v.Artwork = component.Clone()
		result.Value = v
	}
}
