package library_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSnapshotSeedDoesNotVerifyObject(t *testing.T) {
	ctx := t.Context()
	s := testStoreDB(t)
	old := time.Now().UTC().Add(-8 * 24 * time.Hour).Truncate(time.Second)
	now := time.Now().UTC().Truncate(time.Second)
	uri := "spotify:track:freshness"
	added := old.Add(-time.Hour)
	stale := music.Track{URI: uri, Title: "stale", AddedAt: added, MetadataCheckedAt: old}

	// A tagged legacy fallback must retain the age of the source playlist.
	if err := s.Put(ctx, "alice", music.Playlist{ID: "legacy", FetchedAt: now, Tracks: []music.Track{stale}}); err != nil {
		t.Fatal(err)
	}
	check := func(wantTitle string, want time.Time) {
		t.Helper()
		got, err := s.GetTrackMetadata(ctx, "alice", []string{uri})
		if err != nil {
			t.Fatal(err)
		}
		item := got[uri]
		if item.Track.Title != wantTitle || !item.CheckedAt.Equal(want) || !item.Track.MetadataCheckedAt.Equal(want) || !item.Track.AddedAt.IsZero() {
			t.Fatalf("object got %+v, want %q checked %v", item, wantTitle, want)
		}
		var payload string
		if err := s.db.QueryRowContext(ctx, `SELECT payload FROM track_metadata WHERE account=? AND uri=?`, "alice", uri).Scan(&payload); err != nil {
			t.Fatal(err)
		}
		var persisted map[string]any
		if err := json.Unmarshal([]byte(payload), &persisted); err != nil {
			t.Fatal(err)
		}
		if persisted["added_at"] != "0001-01-01T00:00:00Z" {
			t.Fatalf("membership leaked into object: %s", payload)
		}
		if _, ok := persisted["MetadataCheckedAt"]; ok {
			t.Fatalf("ephemeral freshness persisted: %s", payload)
		}
	}
	check("stale", old)
	if err := s.Put(ctx, "alice", music.Playlist{ID: "refresh", FetchedAt: now, Tracks: []music.Track{stale}}); err != nil {
		t.Fatal(err)
	}
	check("stale", old)
	entry, err := s.Get(ctx, "alice", "refresh")
	if err != nil || !entry.FetchedAt.Equal(now) || !entry.Tracks[0].AddedAt.Equal(added) || !entry.Tracks[0].MetadataCheckedAt.IsZero() {
		t.Fatalf("membership or context date changed: %+v, %v", entry, err)
	}
	// A verified unchanged response advances the object's clock, not its payload tag.
	if err := s.PutTrackMetadata(ctx, "alice", []music.Track{stale}, now); err != nil {
		t.Fatal(err)
	}
	check("stale", now)
	// An old tagged response cannot replace a newer verified object even if the
	// playlist itself has a newer fetch timestamp.
	olderPayload := stale
	olderPayload.Title = "obsolete"
	if err := s.Put(ctx, "alice", music.Playlist{ID: "older", FetchedAt: now.Add(time.Hour), Tracks: []music.Track{olderPayload}}); err != nil {
		t.Fatal(err)
	}
	check("stale", now)
	// Untagged snapshot input also cannot claim a newer verification.
	untagged := stale
	untagged.MetadataCheckedAt = time.Time{}
	untagged.Title = "untagged"
	if err := s.Put(ctx, "alice", music.Playlist{ID: "untagged", FetchedAt: now.Add(2 * time.Hour), Tracks: []music.Track{untagged}}); err != nil {
		t.Fatal(err)
	}
	check("stale", now)
}

func TestCoordinatorStaleObjectFallbackDoesNotBecomeFresh(t *testing.T) {
	ctx := t.Context()
	s := testStore(t)
	old := time.Now().UTC().Add(-8 * 24 * time.Hour).Truncate(time.Second)
	now := time.Now().UTC().Truncate(time.Second)
	uri := "spotify:track:failed-refresh"
	stale := music.Track{URI: uri, Title: "old metadata", MetadataCheckedAt: old}
	if err := s.PutTrackMetadata(ctx, "alice", []music.Track{stale}, old); err != nil {
		t.Fatal(err)
	}
	c := library.NewCoordinator(s, providerFunc(func(context.Context, string) (music.Playlist, error) {
		// Simulates a provider hiding a metadata 503 behind stale SQL data.
		return music.Playlist{ID: "list", Tracks: []music.Track{stale}}, nil
	}), "alice")
	defer c.Close()
	if _, err := c.Open(ctx, "list", true); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTrackMetadata(ctx, "alice", []string{uri})
	if err != nil || !got[uri].CheckedAt.Equal(old) || got[uri].Track.Title != stale.Title {
		t.Fatalf("provider fallback freshness: %+v, %v", got, err)
	}
	entry, err := s.Get(ctx, "alice", "list")
	if err != nil || entry.FetchedAt.Before(now) || entry.FetchedAt.After(time.Now().Add(time.Second)) {
		t.Fatalf("playlist context date: %+v, %v", entry, err)
	}
}
