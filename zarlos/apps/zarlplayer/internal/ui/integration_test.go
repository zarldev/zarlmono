package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type savedHomeService struct {
	driverService
	saved      music.Collections
	libraryErr error
}

func (s *savedHomeService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION {
		state := music.ReadState{State: music.Ready}
		var problem *music.Problem
		if s.libraryErr != nil {
			state.State = music.Pending
			problem = &music.Problem{Status: s.libraryErr.Error()}
		}
		return music.Result{Value: music.CollectionDetails{Playlists: s.library, Collections: s.saved, PlaylistProblem: problem}, State: state}, nil
	}
	if kind == music.ARTIST {
		var albums []music.SavedItem
		for _, a := range s.saved.Albums {
			for _, artist := range a.ArtistIDs {
				if artist == id {
					albums = append(albums, a)
				}
			}
		}
		return music.Result{Value: music.ArtistDetails{Albums: music.AlbumPage{ArtistURI: id, Albums: albums, Complete: true, NextOffset: -1}}, State: music.ReadState{State: music.Ready}}, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}
func TestSavedHomeLoadSearchAndArtistNavigation(t *testing.T) {
	s := &savedHomeService{saved: music.Collections{Artists: []music.SavedItem{{ID: "spotify:artist:saved", Name: "Real Saved Artist"}}, Albums: []music.SavedItem{{ID: "spotify:album:saved", Name: "Real Saved Album", Artist: "Real Saved Artist", ArtistIDs: []string{"spotify:artist:saved"}}}, ArtistState: "ready", AlbumState: "ready"}}
	d := remainingPagesDriver(t, s)
	d.has("Real Saved Artist", "Real Saved Album")
	d.key("s")
	for _, r := range "REAL saved" {
		d.key(string(r))
	}
	d.key("enter")
	d.has("Real Saved Artist", "Real Saved Album")
	if len(s.searches) != 0 {
		t.Fatalf("home filter invoked provider search: %v", s.searches)
	}
	d.key("tab")
	d.key("enter")
	d.has("Real Saved Album")
	d.key("enter")
	if len(s.opens) != 1 || s.opens[0] != "spotify:album:saved" {
		t.Fatalf("wrong album opened: %v", s.opens)
	}
}
func TestSavedColumnsLoadEvenWhilePlaylistDiscoveryPending(t *testing.T) {
	s := &savedHomeService{libraryErr: errors.New("loading saved playlists…"), saved: music.Collections{Artists: []music.SavedItem{{ID: "artist", Name: "Saved"}}, ArtistState: "ready", AlbumState: "empty"}}
	d := remainingPagesDriver(t, s)
	d.has("Saved", "loading saved playlists…")
}
func TestFullscreenCaptionSmallerImageAndMetadataOnArt(t *testing.T) {
	s := &driverService{playback: music.Playback{Playing: true, Ready: true, Volume: 55, PositionMS: 30000, Spectrum: []float64{1}, Track: music.Track{URI: "track", Artist: "Artist", Album: "Album", Title: "Song", Label: "Label", Released: "2024", DurationMS: 60000}}}
	d := integrationRepairDriver(t, s)
	d.resize(100, 30)
	d.key("f")
	lines := strings.Split(d.view(), "\n")
	if !strings.Contains(lines[0], "0:30 / 1:00") || !strings.Contains(lines[0], "▶") || !strings.Contains(lines[2], "Artist - Album - Song") {
		t.Fatalf("progress/caption order: %s", d.view())
	}
	if !strings.Contains(d.view(), "Label") || !strings.Contains(d.view(), "2024") {
		t.Fatalf("art metadata absent: %s", d.view())
	}
	if strings.Contains(d.view(), "label:") || strings.Contains(d.view(), "released:") || strings.Contains(d.view(), "track:") {
		t.Fatal("duplicate fullscreen labels")
	}
	if !strings.HasSuffix(lines[len(lines)-1], "55% ●") {
		t.Fatalf("footer volume: %q", lines[len(lines)-1])
	}
}
