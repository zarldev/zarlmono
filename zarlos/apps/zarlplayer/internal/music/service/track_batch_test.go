package service_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type batchEngine struct {
	*fixtureEngine
	calls    [][]string
	failAt   int
	resolver func(context.Context, []string) ([]music.Track, error)
}

func (e *batchEngine) SetTrackResolver(f func(context.Context, []string) ([]music.Track, error)) error {
	e.resolver = f
	return nil
}
func (e *batchEngine) FetchTrackMetadata(_ context.Context, uris []string) ([]music.Track, error) {
	e.calls = append(e.calls, append([]string(nil), uris...))
	if e.failAt < 0 || len(e.calls) == e.failAt {
		return nil, errors.New("provider offline")
	}
	tracks := make([]music.Track, len(uris))
	for i, uri := range uris {
		tracks[i] = music.Track{URI: uri, Title: uri}
	}
	return tracks, nil
}
func newBatchEngine() *batchEngine {
	return &batchEngine{fixtureEngine: &fixtureEngine{state: music.Playback{Ready: true, Account: "alice"}}}
}
func batchService(t *testing.T, store *library.Store, e *batchEngine) *service.Service {
	t.Helper()
	s := service.New(t.Context(), store, e, t.TempDir(), "alice")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestTrackBatchFreshDurableAndAccountScope(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tracks.sqlite")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	uri := "spotify:track:0123456789012345678901"
	if err := store.PutTrackMetadata(ctx, "alice", []music.Track{{URI: uri, Title: "cached"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	engine := newBatchEngine()
	s := batchService(t, store, engine)
	tracks, err := engine.resolver(ctx, []string{uri, uri})
	if err != nil || len(tracks) != 2 || tracks[0].Title != "cached" || len(engine.calls) != 0 {
		t.Fatalf("fresh: %+v %v calls=%d", tracks, err, len(engine.calls))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	engine = newBatchEngine()
	batchService(t, store, engine)
	tracks, err = engine.resolver(ctx, []string{uri})
	if err != nil || len(tracks) != 1 || tracks[0].Title != "cached" || len(engine.calls) != 0 {
		t.Fatalf("reopen: %+v %v", tracks, err)
	}
	other, err := store.GetTrackMetadata(ctx, "bob", []string{uri})
	if err != nil || len(other) != 0 {
		t.Fatalf("cross account: %+v %v", other, err)
	}
}
func TestTrackBatchStaleFallbackAndMissing(t *testing.T) {
	ctx := t.Context()
	store, err := library.Open(filepath.Join(t.TempDir(), "tracks.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	uri := "spotify:track:0123456789012345678901"
	stamp := time.Now().Add(-8 * 24 * time.Hour)
	if err := store.PutTrackMetadata(ctx, "alice", []music.Track{{URI: uri, Title: "stale"}}, stamp); err != nil {
		t.Fatal(err)
	}
	engine := newBatchEngine()
	engine.failAt = -1
	batchService(t, store, engine)
	tracks, err := engine.resolver(ctx, []string{uri, uri})
	if err != nil || len(tracks) != 2 || tracks[0].Title != "stale" || !tracks[0].MetadataCheckedAt.Equal(stamp) {
		t.Fatalf("stale fallback: %+v %v", tracks, err)
	}
	if _, err := engine.resolver(ctx, []string{uri, "spotify:track:9999999999999999999999"}); err == nil {
		t.Fatal("invented missing metadata")
	}
	cached, err := store.GetTrackMetadata(ctx, "alice", []string{uri})
	if err != nil || !cached[uri].CheckedAt.Equal(stamp) {
		t.Fatalf("stale timestamp advanced: %+v %v", cached, err)
	}
}
func TestTrackBatchPartialPersistenceAcrossRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "tracks.sqlite")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	uris := make([]string, 51)
	for i := range uris {
		uris[i] = fmt.Sprintf("spotify:track:%022d", i)
	}
	engine := newBatchEngine()
	engine.failAt = 2
	s := batchService(t, store, engine)
	tracks, err := engine.resolver(ctx, uris)
	if err == nil || len(tracks) != 0 || len(engine.calls) != 2 || len(engine.calls[0]) != 50 || len(engine.calls[1]) != 1 {
		t.Fatalf("partial: len=%d err=%v calls=%v", len(tracks), err, engine.calls)
	}
	cached, err := store.GetTrackMetadata(ctx, "alice", uris)
	if err != nil || len(cached) != 50 {
		t.Fatalf("durable partial: %d %v", len(cached), err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	engine = newBatchEngine()
	batchService(t, store, engine)
	tracks, err = engine.resolver(ctx, uris)
	if err != nil || len(tracks) != 51 || len(engine.calls) != 1 || len(engine.calls[0]) != 1 || engine.calls[0][0] != uris[50] {
		t.Fatalf("retry: len=%d err=%v calls=%v", len(tracks), err, engine.calls)
	}
	for i, track := range tracks {
		if track.URI != uris[i] || !track.AddedAt.IsZero() {
			t.Fatalf("track %d: %+v", i, track)
		}
	}
}
func TestTrackBatchMemoryBoundLargeRequest(t *testing.T) {
	ctx := t.Context()
	store, err := library.Open(filepath.Join(t.TempDir(), "tracks.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	uris := make([]string, 513)
	objects := make([]music.Track, len(uris))
	for i := range uris {
		uris[i] = fmt.Sprintf("spotify:track:%022d", i)
		objects[i] = music.Track{URI: uris[i], Title: strconv.Itoa(i)}
	}
	if err := store.PutTrackMetadata(ctx, "alice", objects, time.Now()); err != nil {
		t.Fatal(err)
	}
	engine := newBatchEngine()
	s := batchService(t, store, engine)
	tracks, err := engine.resolver(ctx, uris)
	if err != nil || len(tracks) != 513 || tracks[0].Title != "0" || tracks[512].Title != "512" || len(engine.calls) != 0 {
		t.Fatalf("large batch: len=%d err=%v calls=%d", len(tracks), err, len(engine.calls))
	}
	// Playback snapshots expose completion details only for metadata retained in
	// RAM. Observe the real cache bound through this public, I/O-free read
	// instead of inspecting the service's private map or exporting its counters.
	retained := 0
	for _, track := range objects {
		engine.mu.Lock()
		engine.state.Track = track
		engine.mu.Unlock()
		if snapshot := s.Snapshot(); snapshot.Details != nil {
			retained++
			if snapshot.Details.Track.URI != track.URI || snapshot.Details.Track.Title != track.Title {
				t.Fatalf("snapshot metadata identity: %+v, want %+v", snapshot.Details.Track, track)
			}
		}
	}
	if retained == 0 || retained > 64 {
		t.Fatalf("large batch retained %d publicly observable metadata snapshots, want 1..64", retained)
	}
	engine.mu.Lock()
	engine.state.Track = music.Track{}
	engine.mu.Unlock()
	// Repeated reads exercise bounded memory without relying on private cache layout.
	tracks, err = engine.resolver(ctx, uris)
	if err != nil || len(tracks) != 513 || len(engine.calls) != 0 {
		t.Fatalf("repeated batch: len=%d err=%v calls=%d", len(tracks), err, len(engine.calls))
	}
}
