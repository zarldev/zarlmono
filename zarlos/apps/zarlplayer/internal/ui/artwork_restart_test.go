package ui_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/app"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type noArtworkNetwork struct{}

func (noArtworkNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("fixture forbids CDN")
}

type restartArtworkGetter struct {
	music.Service
	store    *assets.Store
	calls    atomic.Int32
	playback music.Playback
}

func (s *restartArtworkGetter) Snapshot() music.Playback { return s.playback }

func (s *restartArtworkGetter) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind != music.ARTWORK {
		return s.Service.(music.Getter).Get(ctx, kind, id, q)
	}
	s.calls.Add(1)
	a, layer, at, err := s.store.Get(ctx, id, true)
	return music.Result{Value: a, State: music.ReadState{State: music.Ready, Layer: layer, VerifiedAt: at}}, err
}

type restartArtworkEngine struct {
	app.Engine
	calls atomic.Int32
}

func (e *restartArtworkEngine) Resolve(context.Context, string) (music.Playlist, error) {
	e.calls.Add(1)
	return music.Playlist{}, errors.New("provider must not be called for this cached item")
}
func (e *restartArtworkEngine) CheckVersion(context.Context, string) (string, error) {
	e.calls.Add(1)
	return "", errors.New("version provider must not be called for this fresh item")
}

func TestCachedMusicAndArtworkReopenWithoutNetwork(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "library.sqlite")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const playlistURI = "spotify:playlist:0000000000000000000001"
	const imageURL = "https://i.scdn.co/image/restart-fixture"
	track := music.Track{URI: artworkTrackA, Title: "Cached Song", Artist: "Artist CASE", Album: "Album", ImageURL: imageURL}
	if err := store.Put(ctx, "demo", music.Playlist{ID: playlistURI, Name: "Cached Playlist", Tracks: []music.Track{track}}); err != nil {
		store.Close()
		t.Fatal(err)
	}
	pixels := artPolicyFixturePNG(t)
	key := fmt.Sprintf("%x.img", sha256.Sum256([]byte(imageURL)))
	if err := os.MkdirAll(filepath.Join(dir, "artwork"), 0700); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "artwork", key), pixels, 0600); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	engine := &restartArtworkEngine{Engine: app.NewDemo()}
	service := app.New(ctx, store, engine, dir, "demo")
	t.Cleanup(func() {
		if err := service.Close(); err != nil {
			t.Error(err)
		}
	})
	artStore, err := assets.New(ctx, dir, music.DefaultArtworkPolicy, noArtworkNetwork{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(artStore.Close)
	fixture := &restartArtworkGetter{Service: service, store: artStore, playback: music.Playback{Ready: true, Track: track}}
	result, err := service.Get(ctx, music.PLAYLIST, playlistURI, music.Query{Parts: music.Metadata | music.Tracks})
	if err != nil {
		t.Fatal(err)
	}
	cached := result.Value.(music.PlaylistDetails).Playlist
	if len(cached.Tracks) != 1 || cached.Tracks[0].ImageURL != imageURL || engine.calls.Load() != 0 {
		t.Fatalf("music reference did not survive restart: %+v calls=%d", cached, engine.calls.Load())
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(ctx, fixture, ui.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library load")
	}
	d := &driver{t: t, model: session}
	d.send(batch[0]())
	d.resize(100, 30)
	d.key("enter")
	waitArtworkView(t, d, "Cached Song")
	if engine.calls.Load() != 0 {
		t.Fatalf("reopen fetched provider: %d", engine.calls.Load())
	}
	// Both the selected row and now-playing header render the reopened persisted cover.
	waitArtworkView(t, d, "▀")
	deadline := time.Now().Add(3 * time.Second)
	for fixture.calls.Load() == 0 && time.Now().Before(deadline) {
		d.pulse()
		runtime.Gosched()
	}
	if fixture.calls.Load() != 1 {
		t.Fatalf("header must request persisted artwork once: %d", fixture.calls.Load())
	}
	asset, _, _, err := artStore.Get(ctx, imageURL, true)
	if err != nil || !bytes.Equal(asset.PNG, pixels) {
		t.Fatalf("persisted artwork changed: %v", err)
	}
	d.key("f")
	d.has("Cached Song")
	if fixture.calls.Load() != 1 || engine.calls.Load() != 0 {
		t.Fatalf("fullscreen refetched artwork: header=%d provider=%d", fixture.calls.Load(), engine.calls.Load())
	}
}
