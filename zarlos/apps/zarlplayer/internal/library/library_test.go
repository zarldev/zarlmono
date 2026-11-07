package library_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func testStore(t *testing.T) *library.Store {
	t.Helper()
	s, err := library.Open(filepath.Join(t.TempDir(), "nested", "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

// dbStore owns a separate SQLite handle for fixture-only SQL mutations.
type dbStore struct {
	*library.Store
	db *sql.DB
}

func testStoreDB(t *testing.T) *dbStore {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nested", "library.sqlite")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return &dbStore{Store: s, db: fixtureDB(t, path)}
}

func fixtureDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

type providerFunc func(context.Context, string) (music.Playlist, error)

func (f providerFunc) Resolve(ctx context.Context, id string) (music.Playlist, error) {
	return f(ctx, id)
}

func TestSnapshotAndAccounts(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	tracks := []music.Track{{URI: "duplicate", Title: "first"}, {URI: "duplicate", Title: "second"}, {URI: "other", Title: "third"}}
	if err := s.Put(ctx, "a", music.Playlist{ID: "id", Name: "old", Tracks: tracks}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "b", music.Playlist{ID: "id", Name: "other"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(ctx, "a", "id")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Tracks, tracks) {
		t.Fatalf("tracks: %#v", got.Tracks)
	}
	if got.NextCheck.Sub(got.FetchedAt) != time.Hour {
		t.Fatalf("ordinary interval: %v", got.NextCheck.Sub(got.FetchedAt))
	}
	if err := s.MarkWeekly(ctx, "a", "id", true); err != nil {
		t.Fatal(err)
	}
	got, err = s.Get(ctx, "a", "id")
	if err != nil {
		t.Fatal(err)
	}
	if got.NextCheck.Sub(got.FetchedAt) != 7*24*time.Hour {
		t.Fatal("weekly policy not applied")
	}
	// Cancellation must roll back the complete replacement, including the header.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Put(canceled, "a", music.Playlist{ID: "id", Name: "bad"}); err == nil {
		t.Fatal("canceled write succeeded")
	}
	got, err = s.Get(ctx, "a", "id")
	if err != nil || got.Name != "old" || !reflect.DeepEqual(got.Tracks, tracks) {
		t.Fatalf("partial snapshot: %+v %v", got, err)
	}
	list, err := s.List(ctx, "a")
	if err != nil || len(list) != 1 || len(list[0].Tracks) != 3 {
		t.Fatalf("list: %+v %v", list, err)
	}
	other, err := s.Get(ctx, "b", "id")
	if err != nil || other.Name != "other" {
		t.Fatalf("account leak: %+v %v", other, err)
	}
	_, err = s.Get(ctx, "c", "id")
	if !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestRestartFreshNoProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err = s.Put(ctx, "a", music.Playlist{ID: "id", Tracks: []music.Track{{URI: "u"}}}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := library.NewCoordinator(s, providerFunc(func(context.Context, string) (music.Playlist, error) {
		t.Error("provider called")
		return music.Playlist{}, errors.New("unexpected")
	}), "a")
	defer c.Close()
	p, err := c.Open(ctx, "id", false)
	if err != nil || !p.Cached || p.Status != "cached" || len(p.Tracks) != 1 {
		t.Fatalf("fresh open: %+v %v", p, err)
	}
}

func TestStaleCoalescedAndErrorBackoff(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	now := time.Now().UTC()
	old := music.Playlist{ID: "id", Name: "old", FetchedAt: now.Add(-2 * time.Hour)}
	if err := s.Put(ctx, "a", old); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	c := library.NewCoordinator(s, providerFunc(func(ctx context.Context, id string) (music.Playlist, error) {
		calls.Add(1)
		close(entered)
		select {
		case <-release:
			return music.Playlist{}, errors.New("offline")
		case <-ctx.Done():
			return music.Playlist{}, ctx.Err()
		}
	}), "a")
	defer c.Close()
	p, err := c.Open(ctx, "id", false)
	if err != nil || p.Name != "old" || p.Status != "refreshing" {
		t.Fatalf("stale: %+v %v", p, err)
	}
	<-entered
	for range 10 {
		p, err = c.Open(ctx, "id", false)
		if err != nil || p.Name != "old" {
			t.Fatalf("coalesced: %+v %v", p, err)
		}
	}
	close(release)
	<-c.Updated("id")
	p, err = c.Open(ctx, "id", false)
	if err != nil || p.Name != "old" || p.Status != "refresh error (retry later)" {
		t.Fatalf("backoff: %+v %v", p, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls: %d", calls.Load())
	}
}

func TestCancellationAndClose(t *testing.T) {
	s := testStore(t)
	entered := make(chan struct{})
	exited := make(chan struct{})
	var once sync.Once
	c := library.NewCoordinator(s, providerFunc(func(ctx context.Context, id string) (music.Playlist, error) {
		once.Do(func() { close(entered) })
		<-ctx.Done()
		close(exited)
		return music.Playlist{}, ctx.Err()
	}), "a")
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { _, err := c.Open(ctx, "id", false); result <- err }()
	<-entered
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("open cancellation: %v", err)
	}
	<-exited
	// A new blocked worker must be joined by Close.
	second := make(chan struct{})
	c2 := library.NewCoordinator(s, providerFunc(func(ctx context.Context, id string) (music.Playlist, error) {
		close(second)
		<-ctx.Done()
		return music.Playlist{}, ctx.Err()
	}), "a")
	done := make(chan struct{})
	secondContext := t.Context()
	go func() { c2.Open(secondContext, "another", false); close(done) }()
	<-second
	if err := c2.Close(); err != nil {
		t.Fatal(err)
	}
	<-done
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}
