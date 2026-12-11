package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestMetadataReadCloseFence(t *testing.T) {
	f := newServiceFixture(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	canceled := make(chan struct{})
	f.engine.resolve = func(ctx context.Context, _ string) (music.Playlist, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return music.Playlist{}, ctx.Err()
	}
	read := make(chan error, 1)
	ctx := t.Context()
	go func() { _, err := f.Open(ctx, "spotify:playlist:0123456789012345678901", true); read <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("provider did not start")
	}
	closed := make(chan error, 1)
	go func() { closed <- f.Close() }()
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("Close did not cancel provider read")
	}
	select {
	case err := <-closed:
		t.Fatalf("Close returned before read release: %v", err)
	default:
	}
	close(release)
	select {
	case err := <-read:
		if err == nil {
			t.Fatal("canceled provider read succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("read not canceled")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not join read")
	}
	if _, err := f.Library(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("post-Close admission: %v", err)
	}
}

func TestMetadataReadCanceledCaller(t *testing.T) {
	f := newServiceFixture(t)
	caller, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.Library(caller); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller: %v", err)
	}
	if f.engine.calls.Load() != 0 {
		t.Fatal("canceled read reached provider")
	}
}

func TestMetadataReadsPostCloseAvoidStoreAndProvider(t *testing.T) {
	f := newServiceFixture(t)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Library(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Library after Close: %v", err)
	}
	if _, err := f.SavedCollections(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("SavedCollections after Close: %v", err)
	}
	if f.engine.calls.Load() != 0 {
		t.Fatal("closed read reached provider")
	}
}

func TestMetadataReadsCachedFixture(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()
	if err := f.store.Put(ctx, "a", music.Playlist{ID: "cached", Name: "Playlist"}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutCatalog(ctx, "a", nil, now); err != nil {
		t.Fatal(err)
	}
	items := []music.SavedItem{{ID: "cached-artist", Name: "Artist"}}
	if err := f.store.PutSavedCatalog(ctx, "a", "artists", items, now); err != nil {
		t.Fatal(err)
	}
	if err := f.store.PutSavedCatalog(ctx, "a", "albums", nil, now); err != nil {
		t.Fatal(err)
	}
	lists, err := f.Library(ctx)
	if err != nil || len(lists) != 1 || lists[0].Name != "Playlist" {
		t.Fatalf("Library cache: %+v, %v", lists, err)
	}
	collections, err := f.SavedCollections(ctx)
	if err != nil || len(collections.Artists) != 1 || collections.Artists[0].Name != "Artist" {
		t.Fatalf("SavedCollections cache: %+v, %v", collections, err)
	}
}
