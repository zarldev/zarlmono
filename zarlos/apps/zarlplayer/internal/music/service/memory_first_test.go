package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const memoryFirstLyricsURI = migratedLyricsA

func TestLyricsFreshMemoBeforeSQL(t *testing.T) {
	for _, negative := range []bool{false, true} {
		t.Run(map[bool]string{false: "positive", true: "429"}[negative], func(t *testing.T) {
			s, store, engine := newMigrationLyricsFixture(t)
			ctx := t.Context()
			if negative {
				engine.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 429, RetryAfter: time.Hour})
			}
			first, err := s.Get(ctx, music.LYRICS, memoryFirstLyricsURI, music.Query{})
			if err != nil {
				t.Fatal(err)
			}
			if first.State.NextCheck.IsZero() || !time.Now().Before(first.State.NextCheck) {
				t.Fatalf("missing absolute memo deadline: %+v", first.State)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			second, err := s.Get(ctx, music.LYRICS, memoryFirstLyricsURI, music.Query{})
			if err != nil || second.State.Layer != music.Memory || engine.count() != 1 {
				t.Fatalf("RAM lookup used SQL or wire: %+v err=%v calls=%d", second, err, engine.count())
			}
			component := second.Value.(music.LyricsDetails).LyricsComponent
			if negative {
				if component.State != music.Unavailable || component.Problem == nil || component.Problem.HTTPStatus != 429 {
					t.Fatalf("lost typed denial: %+v", component)
				}
			} else if component.Document.Lines[0].Text != "MiXeD CaSe" {
				t.Fatalf("lost document: %+v", component)
			}
		})
	}
}

func TestLyricsRevalidateBypassesMemoNotDurableCooldown(t *testing.T) {
	s, store, engine := newMigrationLyricsFixture(t)
	ctx := t.Context()
	firstDeadline := time.Now().Add(time.Hour)
	if err := store.PutLyrics(ctx, "a", memoryFirstLyricsURI, library.LyricsRecord{Outcome: "http", Status: 429, RetryAt: firstDeadline}); err != nil {
		t.Fatal(err)
	}
	first, err := s.Get(ctx, music.LYRICS, memoryFirstLyricsURI, music.Query{})
	if err != nil || first.Value.(music.LyricsDetails).Problem.HTTPStatus != 429 {
		t.Fatalf("initial durable denial: %+v %v", first, err)
	}
	secondDeadline := time.Now().Add(2 * time.Hour)
	if err := store.PutLyrics(ctx, "a", memoryFirstLyricsURI, library.LyricsRecord{Outcome: "http", Status: 429, RetryAt: secondDeadline}); err != nil {
		t.Fatal(err)
	}
	refreshed, err := s.Get(ctx, music.LYRICS, memoryFirstLyricsURI, music.Query{Policy: music.Revalidate})
	if err != nil || refreshed.State.Layer != music.Local || refreshed.Value.(music.LyricsDetails).Problem.HTTPStatus != 429 || !refreshed.State.NextCheck.Equal(secondDeadline.Truncate(time.Millisecond)) || engine.count() != 0 {
		t.Fatalf("revalidate must read durable cooldown, not wire: %+v err=%v calls=%d", refreshed, err, engine.count())
	}
}
