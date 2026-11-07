package ui_test

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// durationParityService supplies both list and authoritative detail/artwork results.
type durationParityService struct {
	driverService
	art music.Artwork
}
type blockedDurationParityService struct {
	durationParityService
	entered  chan struct{}
	canceled chan struct{}
}

func (s *blockedDurationParityService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.TRACK && id == durationTrackA {
		select {
		case s.entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		select {
		case s.canceled <- struct{}{}:
		default:
		}
		return music.Result{}, ctx.Err()
	}
	return s.durationParityService.Get(ctx, kind, id, q)
}

func (s *durationParityService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.ARTWORK {
		return music.Result{Value: s.art, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	if kind == music.TRACK {
		for _, p := range s.library {
			for _, track := range p.Tracks {
				if track.URI == id {
					return music.Result{Value: music.TrackDetails{Track: track}, State: music.ReadState{State: music.Ready, Parts: q.Parts}, Artwork: &music.ArtworkComponent{State: music.Ready, Asset: &s.art}}, nil
				}
			}
		}
	}
	return s.driverService.Get(ctx, kind, id, q)
}
func durationParityDriver(t *testing.T, tracks []music.Track, art music.Artwork) (*driver, *bytes.Buffer, *ui.GraphicsOutput) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s := &durationParityService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:duration-parity", Name: "Duration playlist", Tracks: tracks}}, playback: music.Playback{Ready: true}}, art: art}
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	output := &bytes.Buffer{}
	graphics := session.AttachGraphics(output)
	d := &driver{t: t, model: session}
	batch := session.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	d.resize(80, 24)
	d.key("enter")
	return d, output, graphics
}
func durationParityWait(t *testing.T, d *driver, marker string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		if strings.Contains(d.view(), marker) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("missing %q in view:\n%s", marker, d.view())
}
func durationParityWaitArtwork(t *testing.T, d *driver, out *bytes.Buffer, g *ui.GraphicsOutput) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		out.Reset()
		d.model.View()
		_, _ = g.WriteString("\x1b[?1049h\x1b[2J")
		if strings.Contains(out.String(), "a=p,") {
			return out.String()
		}
		runtime.Gosched()
	}
	t.Fatalf("artwork not ready:\n%s", d.view())
	return ""
}
func durationParityRows(d *driver) []string { return strings.Split(d.view(), "\n") }
func durationParityArt(id string) music.Artwork {
	row := strings.Repeat("\x1b[38;2;80;90;130m\x1b[48;2;80;90;130m▀", 10) + "\x1b[0m"
	return music.Artwork{ID: id, PNG: swapPNG(42), Width: 192, Height: 192, FallbackRows: []string{row, row, row, row, row}, PreparedVersion: 1}
}

// durationKindsService supplies the same source through every navigable selection.
type durationKindsService struct {
	driverService
	art  music.Artwork
	gets []music.Kind
	mu   sync.Mutex
}

func (s *durationKindsService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets = append(s.gets, kind)
	state := music.ReadState{State: music.Ready, Parts: q.Parts}
	withArt := func(value music.Entity) music.Result {
		return music.Result{Value: value, State: state, Artwork: &music.ArtworkComponent{State: music.Ready, Asset: &s.art}}
	}
	switch kind {
	case music.ARTWORK:
		return music.Result{Value: s.art, State: state}, nil
	case music.PLAYLIST:
		return withArt(music.PlaylistDetails{Playlist: s.library[0]}), nil
	case music.ARTIST:
		return withArt(music.ArtistDetails{Artist: music.Artist{URI: id, Name: "Artist", ImageURL: s.art.ID}, Albums: music.AlbumPage{ArtistURI: id, Albums: s.collections.Albums, Complete: true, NextOffset: -1}}), nil
	case music.ALBUM:
		return withArt(music.Album{ID: id, Name: "Album", ImageURL: s.art.ID, Tracks: []music.Track{{DurationMS: 120000}, {DurationMS: 125000}}}), nil
	case music.TRACK:
		return withArt(music.TrackDetails{Track: s.library[0].Tracks[0]}), nil
	default:
		return s.driverService.Get(ctx, kind, id, q)
	}
}

func durationKindsDriver(t *testing.T, art music.Artwork) (*driver, *durationKindsService, *bytes.Buffer, *ui.GraphicsOutput) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	const artist = "spotify:artist:0000000000000000000001"
	const album = "spotify:album:0000000000000000000001"
	s := &durationKindsService{driverService: driverService{
		library:     []music.Playlist{{ID: "spotify:playlist:0000000000000000000001", Name: "Playlist", ImageURL: art.ID, Tracks: []music.Track{{URI: durationTrackA, Title: "Track", ImageURL: art.ID, DurationMS: 245000}}}},
		collections: music.Collections{Artists: []music.SavedItem{{ID: artist, Name: "Artist", ImageURL: art.ID}}, Albums: []music.SavedItem{{ID: album, Name: "Album", ImageURL: art.ID, ArtistIDs: []string{artist}}}, ArtistState: "ready", AlbumState: "ready"},
		playback:    music.Playback{Ready: true},
	}, art: art}
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	out := &bytes.Buffer{}
	g := session.AttachGraphics(out)
	// A terminal enters the alternate screen once, not at each image refresh.
	// Re-entering it intentionally invalidates the renderer's pixel ownership.
	if _, err := g.WriteString("\x1b[?1049h"); err != nil {
		t.Fatal(err)
	}
	d := &driver{t: t, model: session}
	batch := session.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	d.resize(80, 24)
	return d, s, out, g
}

func durationKindsPlacement(t *testing.T, d *driver, out *bytes.Buffer, g *ui.GraphicsOutput, art music.Artwork, marker string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		out.Reset()
		d.model.View()
		_, _ = g.WriteString("\x1b[2J")
		text := out.String()
		if strings.Contains(d.view(), marker) && strings.Contains(text, "a=p,i=") {
			if !strings.Contains(text, "c=10,r=5") || !strings.Contains(text, "\x1b[17;1H") || !strings.Contains(text, "a=p,i="+strconv.FormatUint(uint64(ui.GraphicsPreviewID(art.PNG)), 10)+",") {
				t.Fatalf("%s geometry/identity: %q", marker, text)
			}
			return text
		}
		runtime.Gosched()
	}
	t.Fatalf("%s artwork not placed: %s", marker, d.view())
	return ""
}

func durationKindsGet(t *testing.T, s *durationKindsService, kind music.Kind) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, got := range s.gets {
		if got == kind {
			return
		}
	}
	t.Fatalf("provider never fetched %s: %v", kind, s.gets)
}

// heldPaneDurationService deliberately returns a completed old Get after selection changes.
type heldPaneDurationService struct {
	*albumMigrationService
	hold      atomic.Bool
	entered   chan struct{}
	release   chan struct{}
	completed chan struct{}
}

func (s *heldPaneDurationService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.ALBUM && id == paneAlbumA && s.hold.Load() {
		select {
		case s.entered <- struct{}{}:
		default:
		}
		<-s.release // intentionally ignore cancellation to emulate a late provider response
		s.completed <- struct{}{}
		return music.Result{Value: music.Album{ID: paneAlbumA, Name: "Album A", Tracks: []music.Track{{DurationMS: 120000}, {DurationMS: 125000}}}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.Tracks}}, nil
	}
	return s.albumMigrationService.Get(ctx, kind, id, q)
}

func heldPaneDurationDriver(t *testing.T) (*driver, *heldPaneDurationService) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	base := &albumMigrationService{driverService: driverService{collections: music.Collections{
		Artists:     []music.SavedItem{{ID: paneArtistID, Name: "Artist"}},
		Albums:      []music.SavedItem{{ID: paneAlbumA, Name: "Album A", ArtistIDs: []string{paneArtistID}}, {ID: paneAlbumB, Name: "Album B", ArtistIDs: []string{paneArtistID}}},
		ArtistState: "ready", AlbumState: "ready",
	}, playback: music.Playback{Ready: true}}, albums: map[string]music.Result{}, updates: map[string]chan struct{}{}}
	base.setAlbum(music.Result{Value: music.Album{ID: paneAlbumA, Name: "Album A", Tracks: []music.Track{{DurationMS: 120000}, {DurationMS: 125000}}}, State: music.ReadState{State: music.Ready, Parts: music.Metadata | music.Tracks}})
	s := &heldPaneDurationService{albumMigrationService: base, entered: make(chan struct{}, 1), release: make(chan struct{}), completed: make(chan struct{}, 1)}
	session, err := ui.NewSession(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	t.Cleanup(func() {
		select {
		case <-s.release:
		default:
			close(s.release)
		}
	})
	d := &driver{t: t, model: session}
	batch := session.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	d.resize(90, 25)
	d.key("tab")
	d.key("enter")
	durationParityWait(t, d, "4:05")
	return d, s
}
