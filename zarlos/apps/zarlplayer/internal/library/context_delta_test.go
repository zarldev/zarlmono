package library_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestContextDeltaWritesAndRollback(t *testing.T) {
	s := testStoreDB(t)
	ctx := t.Context()
	at := time.Unix(1700000000, 0).UTC()
	a := music.Track{URI: "spotify:track:a", Title: "A", Artist: "artist", Album: "album", ImageURL: "image", DurationMS: 123, AddedAt: at, Label: "label", Released: "2024"}
	b := a
	b.Title = "B"
	b.AddedAt = at.Add(time.Hour)
	c := a
	c.URI = "spotify:track:c"
	c.Title = "C"
	c.AddedAt = time.Time{}
	p := music.Playlist{ID: "spotify:playlist:delta", Name: "initial", Version: "v1", FetchedAt: at, Tracks: []music.Track{a, b}}
	if err := s.Put(ctx, "account", p); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE delta_audit (kind TEXT NOT NULL, position INTEGER NOT NULL)`,
		`CREATE TRIGGER delta_insert AFTER INSERT ON tracks BEGIN INSERT INTO delta_audit VALUES('insert',new.position); END`,
		`CREATE TRIGGER delta_update AFTER UPDATE ON tracks BEGIN INSERT INTO delta_audit VALUES('update',new.position); END`,
		`CREATE TRIGGER delta_delete AFTER DELETE ON tracks BEGIN INSERT INTO delta_audit VALUES('delete',old.position); END`,
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want []string) {
		t.Helper()
		got := readDeltaAudit(t, s.db, ctx)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("writes: got %v, want %v", got, want)
		}
		if _, err := s.db.ExecContext(ctx, `DELETE FROM delta_audit`); err != nil {
			t.Fatal(err)
		}
	}
	p.Name = "new"
	p.Version = "v2"
	p.FetchedAt = at.Add(time.Hour)
	if err := s.Put(ctx, "account", p); err != nil {
		t.Fatal(err)
	}
	check(nil)
	p.Tracks = []music.Track{b, a}
	if err := s.Put(ctx, "account", p); err != nil {
		t.Fatal(err)
	}
	check([]string{"update0", "update1"})
	p.Tracks = append(p.Tracks, c)
	if err := s.Put(ctx, "account", p); err != nil {
		t.Fatal(err)
	}
	check([]string{"insert2"})
	p.Tracks = p.Tracks[:2]
	if err := s.Put(ctx, "account", p); err != nil {
		t.Fatal(err)
	}
	check([]string{"delete2"})
	old, err := s.Get(ctx, "account", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_object BEFORE INSERT ON track_metadata WHEN new.uri='spotify:track:bad' BEGIN SELECT RAISE(FAIL,'bad object'); END`); err != nil {
		t.Fatal(err)
	}
	p.Name = "uncommitted"
	p.Version = "v3"
	p.FetchedAt = at.Add(2 * time.Hour)
	p.Tracks = []music.Track{a, {URI: "spotify:track:bad"}}
	if err := s.Put(ctx, "account", p); err == nil {
		t.Fatal("object seed should fail")
	}
	check(nil)
	got, err := s.Get(ctx, "account", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, old) {
		t.Fatalf("partial snapshot after rollback: got %+v want %+v", got, old)
	}
}

func readDeltaAudit(t *testing.T, db *sql.DB, ctx context.Context) []string {
	t.Helper()
	rows, err := db.QueryContext(ctx, `SELECT kind,position FROM delta_audit ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var kind string
		var pos int
		if err := rows.Scan(&kind, &pos); err != nil {
			t.Fatal(err)
		}
		got = append(got, kind+string(rune('0'+pos)))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestContextCachePolicy(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "cache.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-2 * time.Hour)
	for _, tc := range []struct {
		id       string
		interval time.Duration
	}{
		{"spotify:album:albumid", 7 * 24 * time.Hour}, {"spotify:track:trackid", 7 * 24 * time.Hour},
		{"spotify:playlist:listid", time.Hour}, {"plain", time.Hour}, {"spotify:album:", time.Hour},
	} {
		if err := s.Put(ctx, "a", music.Playlist{ID: tc.id, FetchedAt: at}); err != nil {
			t.Fatal(err)
		}
		p, err := s.Get(ctx, "a", tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.NextCheck.Sub(p.FetchedAt); got != tc.interval {
			t.Fatalf("%q interval %v", tc.id, got)
		}
	}
	if err := s.MarkWeekly(ctx, "a", "spotify:album:albumid", true); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkWeekly(ctx, "a", "spotify:album:albumid", false); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkWeekly(ctx, "a", "plain", true); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id       string
		interval time.Duration
	}{{"spotify:album:albumid", 7 * 24 * time.Hour}, {"plain", 7 * 24 * time.Hour}} {
		if err := s.Touch(ctx, "a", tc.id, at.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		p, err := s.Get(ctx, "a", tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.NextCheck.Sub(p.FetchedAt); got != tc.interval {
			t.Fatalf("touch %q interval %v", tc.id, got)
		}
	}
	if err := s.MarkWeekly(ctx, "a", "plain", false); err != nil {
		t.Fatal(err)
	}
	p, err := s.Get(ctx, "a", "plain")
	if err != nil {
		t.Fatal(err)
	}
	if p.NextCheck.Sub(p.FetchedAt) != time.Hour {
		t.Fatal("weekly playlist did not restore hourly interval")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	providerCalls := 0
	coordinator := library.NewCoordinator(s, providerFunc(func(context.Context, string) (music.Playlist, error) {
		providerCalls++
		return music.Playlist{}, errors.New("unexpected metadata fetch")
	}), "a")
	defer coordinator.Close()
	p, err = coordinator.Open(ctx, "spotify:album:albumid", false)
	if err != nil || !p.Cached || p.Status != "cached" || providerCalls != 0 {
		t.Fatalf("reopened album: %+v %v calls=%d", p, err, providerCalls)
	}
	playlist, err := s.Get(ctx, "a", "spotify:playlist:listid")
	if err != nil || playlist.NextCheck.Sub(playlist.FetchedAt) != time.Hour {
		t.Fatalf("playlist policy: %+v %v", playlist, err)
	}
}
