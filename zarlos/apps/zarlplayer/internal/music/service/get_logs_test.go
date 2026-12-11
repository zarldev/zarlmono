package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestRuntimeLogsLocalAndNoSelfGrowth(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	first, err := f.Get(ctx, music.LOGS, "runtime", music.Query{})
	if err != nil || first.State.Layer != music.Local || first.State.State != music.Ready || first.State.Parts != music.Metadata {
		t.Fatalf("logs: %+v %v", first.State, err)
	}
	initial := len(first.Value.(music.LogDetails).Entries)
	for range 100 {
		r, e := f.Get(ctx, music.LOGS, "runtime", music.Query{})
		if e != nil || len(r.Value.(music.LogDetails).Entries) != initial {
			t.Fatalf("poll changed logs: %v", e)
		}
	}
	if _, e := f.Get(ctx, music.LOGS, "other", music.Query{}); !errors.Is(e, music.ErrInvalidRef) {
		t.Fatalf("invalid id: %v", e)
	}
	if _, e := f.Get(ctx, music.LOGS, "runtime", music.Query{Offset: 1}); !errors.Is(e, music.ErrInvalidRef) {
		t.Fatalf("invalid query: %v", e)
	}
}

func TestControlledProblemDedupAndPrivacy(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	secret := "AuthorizationCode-supersecret"
	raw := "https://secret.example/auth?token=" + secret
	if _, err := f.Get(ctx, music.TRACK, raw+"/bad", music.Query{}); !errors.Is(err, music.ErrInvalidRef) {
		t.Fatalf("bad ref: %v", err)
	}
	album := externalAlbumFixture()
	album.FetchedAt = time.Now().Add(-time.Hour)
	album.NextCheck = time.Now().Add(-time.Minute)
	if err := f.store.Put(ctx, "a", album); err != nil {
		t.Fatal(err)
	}
	retry := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	firstRetry := retry
	f.engine.resolve = func(_ context.Context, _ string) (music.Playlist, error) {
		return music.Playlist{}, fmt.Errorf("%s: %w", raw, &music.ProviderHTTPError{Status: 503, RetryAt: retry})
	}
	q := music.Query{Parts: music.Metadata | music.Tracks, Policy: music.Revalidate}
	for range 2 {
		r, err := f.Get(ctx, music.ALBUM, externalAlbum, q)
		if err != nil || r.State.RefreshProblem == nil {
			t.Fatalf("album problem: %+v %v", r, err)
		}
	}
	logs, err := f.Get(ctx, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, v := range logs.Value.(music.LogDetails).Entries {
		b, err := json.Marshal(v)
		if err != nil || strings.Contains(string(b), secret) || strings.Contains(string(b), "secret.example") {
			t.Fatalf("leaked diagnostic: %s %v", b, err)
		}
		if v.Operation == "get album" && v.HTTPStatus == 503 {
			count++
			if !v.Cached || !v.RetryAt.Equal(retry) {
				t.Fatalf("metadata: %+v", v)
			}
		}
	}
	if count != 1 {
		t.Fatalf("dedup: %d entries=%+v", count, logs.Value)
	}
	retry = firstRetry.Add(time.Minute)
	secondAlbum := album
	secondAlbum.ID = "spotify:album:0123456789ABCDEFGHIJKM"
	if err := f.store.Put(ctx, "a", secondAlbum); err != nil {
		t.Fatal(err)
	}
	r, err := f.Get(ctx, music.ALBUM, secondAlbum.ID, q)
	if err != nil || r.State.RefreshProblem == nil || !r.State.RefreshProblem.RetryAt.Equal(retry) {
		t.Fatalf("changed retry: %+v %v", r, err)
	}
	logs, err = f.Get(ctx, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	deadlines := map[time.Time]int{}
	for _, entry := range logs.Value.(music.LogDetails).Entries {
		if entry.Operation == "get album" && entry.HTTPStatus == 503 {
			deadlines[entry.RetryAt]++
		}
	}
	if deadlines[firstRetry] != 1 || deadlines[retry] != 1 || len(deadlines) != 2 {
		t.Fatalf("retry deadline dedup: %+v", deadlines)
	}
	lyricsService, store, _ := newMigrationLyricsFixture(t)
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: retry}); err != nil {
		t.Fatal(err)
	}
	lyricsService.EnableLyricsFallback(&migrationFallback{failure: music.LyricsHTTPError{Status: 503}})
	lr, err := lyricsService.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil || lr.Value.(music.LyricsDetails).Problem == nil || lr.Value.(music.LyricsDetails).Problem.HTTPStatus != 503 {
		t.Fatalf("fallback result: %+v %v", lr, err)
	}
	lyricLogs, err := lyricsService.Get(ctx, music.LOGS, "runtime", music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range lyricLogs.Value.(music.LogDetails).Entries {
		if entry.Operation == "get lyrics" && entry.HTTPStatus == 503 {
			if entry.Component != "lrclib" || entry.Cached {
				t.Fatalf("lyrics attribution: %+v", entry)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("missing fallback diagnostic: %+v", lyricLogs.Value)
	}
}
