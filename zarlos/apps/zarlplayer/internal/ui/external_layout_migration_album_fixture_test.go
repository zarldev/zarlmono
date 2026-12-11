package ui_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

const paneArtistID = "spotify:artist:pane"
const paneAlbumA = "spotify:album:A"
const paneAlbumB = "spotify:album:B"

type albumMigrationService struct {
	driverService
	mu          sync.RWMutex
	albums      map[string]music.Result
	updates     map[string]chan struct{}
	playKind    music.Kind
	playID      string
	playOptions music.PlayOptions
}

func (s *albumMigrationService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.ALBUM {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.opens = append(s.opens, id)
		if result, ok := s.albums[id]; ok {
			return result, nil
		}
	}
	if kind != music.ALBUM {
		s.mu.Lock()
		defer s.mu.Unlock()
	}
	return s.driverService.Get(ctx, kind, id, q)
}

func (s *albumMigrationService) PlayEntity(ctx context.Context, kind music.Kind, id string, opts music.PlayOptions) (music.Playback, error) {
	s.playKind, s.playID, s.playOptions = kind, id, opts
	return s.driverService.PlayEntity(ctx, kind, id, opts)
}

func (s *albumMigrationService) setAlbum(result music.Result) {
	s.mu.Lock()
	if previous := s.updates[paneAlbumA]; previous != nil {
		close(previous)
	}
	updated := make(chan struct{})
	s.updates[paneAlbumA] = updated
	result.Updated = updated
	s.albums[paneAlbumA] = result
	s.mu.Unlock()
}

func (s *albumMigrationService) album(id string) music.Result {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.albums[id]
}

func (s *albumMigrationService) setAlbums(albums []music.SavedItem) {
	s.mu.Lock()
	s.collections.Albums = albums
	s.mu.Unlock()
}

func albumMigrationDriver(t *testing.T, tracks []music.Track, snapshots ...music.Result) (*driver, *albumMigrationService) {
	t.Helper()
	s := &albumMigrationService{driverService: driverService{
		collections: music.Collections{
			Artists:     []music.SavedItem{{ID: paneArtistID, Name: "Artist"}},
			Albums:      []music.SavedItem{{ID: paneAlbumA, Name: "Album A", ArtistIDs: []string{paneArtistID}}, {ID: paneAlbumB, Name: "Album B", ArtistIDs: []string{paneArtistID}}},
			ArtistState: "ready", AlbumState: "ready",
		},
		playback: music.Playback{Ready: true},
	}, albums: map[string]music.Result{
		paneAlbumA: {Value: music.Album{ID: paneAlbumA, Name: "Album A", Tracks: tracks}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.Tracks}},
	}, updates: make(map[string]chan struct{})}
	if len(snapshots) != 0 {
		s.setAlbum(snapshots[0])
	} else {
		s.setAlbum(s.album(paneAlbumA))
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	d := &driver{t: t, model: session}
	init := session.Init()
	if init == nil {
		t.Fatal("missing startup command")
	}
	batch, ok := init().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library command")
	}
	d.send(batch[0]())
	d.resize(90, 25)
	d.key("tab")
	d.key("enter")
	if len(tracks) > 0 {
		waitForNavigationView(t, d, tracks[0].Title)
	}
	return d, s
}

func albumMigrationTracks(n int) []music.Track {
	tracks := make([]music.Track, n)
	for i := range tracks {
		tracks[i] = music.Track{URI: fmt.Sprintf("spotify:track:%d", i), Title: fmt.Sprintf("Song %02d", i)}
	}
	return tracks
}
