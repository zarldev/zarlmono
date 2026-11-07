package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestGetAlbumFreshPersistentOffline(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	album := externalAlbumFixture()
	album.FetchedAt = time.Now()
	album.NextCheck = time.Now().Add(time.Hour)
	if err := f.store.Put(ctx, "a", album); err != nil {
		t.Fatal(err)
	}
	f.engine.resolve = func(context.Context, string) (music.Playlist, error) {
		t.Error("fresh contacted provider")
		return music.Playlist{}, nil
	}
	q := music.Query{Parts: music.Metadata | music.Tracks}
	for range 2 {
		r, err := f.Get(ctx, music.ALBUM, externalAlbum, q)
		if err != nil || len(r.Value.(music.Album).Tracks) != 1 {
			t.Fatalf("cached: %+v %v", r, err)
		}
	}
	if f.engine.calls.Load() != 0 {
		t.Fatal("provider called")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := library.Open(filepath.Join(f.dir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	again := service.New(ctx, store, &fixtureEngine{}, f.dir, "a")
	t.Cleanup(func() {
		if err := again.Close(); err != nil {
			t.Error(err)
		}
	})
	r, err := again.Get(ctx, music.ALBUM, externalAlbum, q)
	if err != nil || r.State.Layer != music.Local || len(r.Value.(music.Album).Tracks) != 1 {
		t.Fatalf("reopen: %+v %v", r, err)
	}
}

func TestGetAlbumStaleFailureKeepsValue(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	album := externalAlbumFixture()
	album.FetchedAt = time.Now().Add(-time.Hour)
	album.NextCheck = time.Now().Add(-time.Second)
	if err := f.store.Put(ctx, "a", album); err != nil {
		t.Fatal(err)
	}
	f.engine.resolve = func(context.Context, string) (music.Playlist, error) {
		return music.Playlist{}, errors.New("503 unavailable")
	}
	q := music.Query{Parts: music.Metadata | music.Tracks}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r, err := f.Get(ctx, music.ALBUM, externalAlbum, q)
		if err != nil || len(r.Value.(music.Album).Tracks) != 1 {
			t.Fatalf("stale: %+v %v", r, err)
		}
		if r.State.RefreshProblem != nil {
			if r.State.VerifiedAt.After(album.FetchedAt.Add(time.Second)) {
				t.Fatal("failure advanced stamp")
			}
			if f.engine.calls.Load() == 0 {
				t.Fatal("refresh did not contact provider")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("refresh failure not visible")
}

func TestGetAlbumCloseCancelsProvider(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	started := make(chan struct{})
	exited := make(chan struct{})
	f.engine.resolve = func(request context.Context, _ string) (music.Playlist, error) {
		close(started)
		<-request.Done()
		close(exited)
		return music.Playlist{}, request.Err()
	}
	finished := make(chan error, 1)
	go func() {
		_, err := f.Get(ctx, music.ALBUM, externalAlbum, music.Query{Parts: music.Tracks})
		finished <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("not started")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("provider not joined")
	}
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("closed read succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("read did not exit")
	}
}
