package ui_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	musicservice "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/demo"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type reopenedArtistService struct {
	music.Service
	artist string
	reads  []music.Query
}

func (s *reopenedArtistService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION && q.Search == "" {
		return music.Result{Value: music.CollectionDetails{Collections: music.Collections{Artists: []music.SavedItem{{ID: s.artist, Name: "Artist CASE"}}, ArtistState: "ready"}}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	if kind == music.ARTIST {
		s.reads = append(s.reads, q)
	}
	return s.Service.Get(ctx, kind, id, q)
}

func TestReopenedArtistPagesExpandThroughNormalGetWithoutProvider(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "library.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const artist = "spotify:artist:0123456789012345678901"
	for offset := 0; offset < 30; offset += 10 {
		items := make([]music.SavedItem, 10)
		for i := range items {
			items[i] = music.SavedItem{ID: fmt.Sprintf("spotify:album:%022d", offset+i), Name: fmt.Sprintf("Album %02d", 29-offset-i), ArtistIDs: []string{artist}}
		}
		page := music.AlbumPage{ArtistURI: artist, Scope: "artist-releases-v1", Albums: items, Offset: offset, NextOffset: offset + 10, CheckedAt: time.Now()}
		if offset == 20 {
			page.Complete = true
			page.NextOffset = -1
		}
		if err := store.PutArtistPage(ctx, "demo", page); err != nil {
			store.Close()
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	svc := musicservice.New(ctx, store, demo.NewDemo(), dir, "demo")
	t.Cleanup(func() { svc.Close() })
	wrapped := &reopenedArtistService{Service: svc, artist: artist}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(ctx, wrapped, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing startup collection")
	}
	d.send(batch[0]())
	d.resize(90, 25)
	d.key("tab")
	d.key("enter")
	d.has("Album 20")
	if len(wrapped.reads) != 3 {
		t.Fatalf("local expansion reads=%d; want 3", len(wrapped.reads))
	}
	for _, q := range wrapped.reads {
		if q.Policy != music.PreferLocal && q.Policy != music.LocalOnly {
			t.Fatalf("provider revalidation requested: %+v", q)
		}
	}
	for range 30 {
		d.key("up")
	}
	d.has("Album 00")
	for range 30 {
		d.key("down")
	}
	d.has("Album 29")
	d.key("t")
	d.has("▸ Album 29")
}
