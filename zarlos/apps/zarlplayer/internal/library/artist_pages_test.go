package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestArtistPagesDurableIsolatedMonotonic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pages.db")
	a, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	artist := "spotify:artist:0123456789012345678901"
	if _, ok, err := a.GetArtistPage(ctx, "a", artist, 0); err != nil || ok {
		t.Fatalf("unknown: %v %v", ok, err)
	}
	stamp := time.Now().UTC()
	p := music.AlbumPage{ArtistURI: artist, Offset: 0, NextOffset: 10, Albums: []music.SavedItem{{ID: "first", ArtistIDs: []string{"x"}}}, CheckedAt: stamp}
	if err := a.PutArtistPage(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	p.Albums[0].ArtistIDs[0] = "mutated"
	if err := a.PutArtistPage(ctx, "b", music.AlbumPage{ArtistURI: artist, Offset: 0, Complete: true, NextOffset: -1, CheckedAt: stamp}); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	got, ok, err := b.GetArtistPage(ctx, "a", artist, 0)
	if err != nil || !ok || got.Albums[0].ArtistIDs[0] != "x" {
		t.Fatalf("restart: %+v %v %v", got, ok, err)
	}
	got.Albums[0].ArtistIDs[0] = "changed"
	if err := b.PutArtistPage(ctx, "a", music.AlbumPage{ArtistURI: artist, Offset: 0, Complete: true, NextOffset: -1, CheckedAt: stamp.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	got, _, err = b.GetArtistPage(ctx, "a", artist, 0)
	if err != nil || got.Albums[0].ArtistIDs[0] != "x" {
		t.Fatalf("stale overwrite: %+v %v", got, err)
	}
	empty, ok, err := b.GetArtistPage(ctx, "b", artist, 0)
	if err != nil || !ok || !empty.Complete || empty.Albums == nil {
		t.Fatalf("empty: %+v %v %v", empty, ok, err)
	}
	if _, ok, err = b.GetArtistPage(ctx, "other", artist, 0); err != nil || ok {
		t.Fatalf("cross account: %v %v", ok, err)
	}
	if err = b.PutArtistPage(ctx, "a", music.AlbumPage{ArtistURI: artist, Offset: 10, NextOffset: 10, CheckedAt: stamp}); err == nil {
		t.Fatal("invalid next accepted")
	}
}

func TestArtistPageScopeCompatibility(t *testing.T) {
	ctx := t.Context()
	s, err := library.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	artist := "spotify:artist:0123456789012345678901"
	p := music.AlbumPage{ArtistURI: artist, Offset: 0, Complete: true, NextOffset: -1, CheckedAt: time.Now()}
	if err := s.PutArtistPage(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	old, found, err := s.GetArtistPage(ctx, "a", artist, 0)
	if err != nil || !found || old.Scope != "" {
		t.Fatalf("legacy scope lost: %+v %v %v", old, found, err)
	}
	p.Scope = "unknown-cursor"
	if err := s.PutArtistPage(ctx, "a", p); err == nil {
		t.Fatal("unsupported scope accepted")
	}
	p.Scope = "artist-releases-v1"
	p.CheckedAt = p.CheckedAt.Add(time.Second)
	if err := s.PutArtistPage(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	current, found, err := s.GetArtistPage(ctx, "a", artist, 0)
	if err != nil || !found || current.Scope != p.Scope {
		t.Fatalf("scoped page lost: %+v %v %v", current, found, err)
	}
}

func TestArtistPageBoundsAndCorruptionRepair(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db := fixtureDB(t, path)
	artist := "spotify:artist:0123456789012345678901"
	p := music.AlbumPage{ArtistURI: artist, Offset: 990, NextOffset: 1000, CheckedAt: time.Now()}
	if err := s.PutArtistPage(ctx, "a", p); err == nil {
		t.Fatal("unbounded next accepted")
	}
	p.Complete, p.NextOffset = true, -1
	p.CheckedAt = time.Now().Add(2 * time.Minute)
	if err := s.PutArtistPage(ctx, "a", p); err == nil {
		t.Fatal("future page accepted")
	}
	p.CheckedAt = time.Now()
	if err := s.PutArtistPage(ctx, "a", p); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE artist_album_pages SET payload='{' WHERE account='a' AND artist=?`, artist); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.GetArtistPage(ctx, "a", artist, 990); err != nil || found {
		t.Fatalf("corrupt page: %v %v", found, err)
	}
	if err := s.PutArtistPage(ctx, "a", p); err != nil {
		t.Fatalf("repair: %v", err)
	}
	if _, found, err := s.GetArtistPage(ctx, "a", artist, 990); err != nil || !found {
		t.Fatalf("repaired page: %v %v", found, err)
	}
}

func TestArtistPageEpochOnlyPageZero(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db := fixtureDB(t, path)
	artist := "spotify:artist:0123456789012345678901"
	base := time.Now().Add(-time.Hour).UTC()
	put := func(offset int, at time.Time) {
		t.Helper()
		if err := s.PutArtistPage(ctx, "a", music.AlbumPage{ArtistURI: artist, Offset: offset, NextOffset: offset + 10, CheckedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	put(0, base)
	put(10, base.Add(time.Minute))
	check := func(account string, want time.Time) {
		t.Helper()
		got, err := s.ArtistPageEpoch(ctx, account, artist)
		if err != nil || !got.Equal(want) {
			t.Fatalf("epoch %q: %v want %v err %v", account, got, want, err)
		}
	}
	check("a", base)
	check("b", time.Time{})
	put(0, base.Add(2*time.Minute))
	check("a", base.Add(2*time.Minute))
	if _, err := db.ExecContext(ctx, `UPDATE artist_album_pages SET checked_at=? WHERE account='a' AND artist=? AND offset=0`, time.Now().Add(2*time.Minute).UnixNano(), artist); err != nil {
		t.Fatal(err)
	}
	check("a", time.Time{})
}
