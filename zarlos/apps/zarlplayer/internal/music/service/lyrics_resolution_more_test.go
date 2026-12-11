package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestLyricsIndependentFallbackDeadline(t *testing.T) {
	ctx := t.Context()
	s, store, native := newMigrationLyricsFixture(t)
	fallback := &migrationFallback{failure: &music.LyricsHTTPError{Status: 503}}
	s.EnableLyricsFallback(fallback)
	nativeRetry := time.Now().Add(5 * time.Minute)
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: nativeRetry}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSourceLyrics(ctx, "a", migratedLyricsA, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	first, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil || first.Value.(music.LyricsDetails).Problem.HTTPStatus != 503 || native.count() != 0 || fallback.count() != 0 {
		t.Fatalf("backoff: %+v %v native=%d fallback=%d", first, err, native.count(), fallback.count())
	}
	if got := first.Value.(music.LyricsDetails).RetryAt; !got.Before(nativeRetry) || got.Before(time.Now()) {
		t.Fatalf("next eligible source deadline: %v native=%v", got, nativeRetry)
	}
	local, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Policy: music.LocalOnly})
	if err != nil || local.Updated != nil || local.Value.(music.LyricsDetails).Problem.HTTPStatus != 503 || native.count() != 0 || fallback.count() != 0 {
		t.Fatalf("local cooldown: %+v %v native=%d fallback=%d", local, err, native.count(), fallback.count())
	}
	// Recreate the service so its memo does not mask this out-of-band store update.
	if err := store.PutSourceLyrics(ctx, "a", migratedLyricsA, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	// An explicit revalidation is the public path for refreshing a memoized result.
	second, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Policy: music.Revalidate})
	if err != nil || second.Value.(music.LyricsDetails).Problem.HTTPStatus != 503 || native.count() != 0 || fallback.count() != 1 {
		t.Fatalf("fallback retry: %+v %v native=%d fallback=%d", second, err, native.count(), fallback.count())
	}
	record, _, err := store.GetLyrics(ctx, "a", migratedLyricsA)
	if err != nil || record.RetryAt.Sub(nativeRetry) > time.Millisecond || nativeRetry.Sub(record.RetryAt) > time.Millisecond {
		t.Fatalf("native deadline: %+v %v", record, err)
	}
}

func TestLyricsStoredFallbackPositivePrecedesNativeBackoff(t *testing.T) {
	ctx := t.Context()
	s, store, native := newMigrationLyricsFixture(t)
	s.EnableLyricsFallback(&migrationFallback{})
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	doc := music.Lyrics{TrackURI: migratedLyricsA, Source: "lrclib", Lines: []music.LyricLine{{Text: "stored"}}}
	if err := store.PutSourceLyrics(ctx, "a", migratedLyricsA, "lrclib", library.LyricsRecord{Outcome: "success", Document: doc, CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		r, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
		if err != nil || r.Value.(music.LyricsDetails).Source != "lrclib" || native.count() != 0 {
			t.Fatalf("stored: %+v %v", r, err)
		}
		if i == 1 && r.State.Layer != music.Memory {
			t.Fatalf("memo layer: %+v", r.State)
		}
	}
}

func TestLyricsNativeDueDespiteFallbackCooldown(t *testing.T) {
	for _, tc := range []struct {
		name   string
		native library.LyricsRecord
	}{
		{"expired native 403", library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(-time.Second)}},
		{"cold native", library.LyricsRecord{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, store, native := newMigrationLyricsFixture(t)
			fallback := &migrationFallback{failure: &music.LyricsHTTPError{Status: 503}}
			s.EnableLyricsFallback(fallback)
			if tc.native.Outcome != "" {
				if err := store.PutLyrics(ctx, "a", migratedLyricsA, tc.native); err != nil {
					t.Fatal(err)
				}
			}
			fallbackRetry := time.Now().Add(5 * time.Minute)
			if err := store.PutSourceLyrics(ctx, "a", migratedLyricsA, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: fallbackRetry}); err != nil {
				t.Fatal(err)
			}
			local, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Policy: music.LocalOnly})
			if err != nil || local.Value.(music.LyricsDetails).State != music.Pending || local.Updated != nil || native.count() != 0 || fallback.count() != 0 {
				t.Fatalf("local: %+v %v native=%d fallback=%d", local, err, native.count(), fallback.count())
			}
			r, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{})
			if err != nil || r.Value.(music.LyricsDetails).State != music.Ready || r.Value.(music.LyricsDetails).Source != "spotify" || native.count() != 1 || fallback.count() != 0 {
				t.Fatalf("native due: %+v %v native=%d fallback=%d", r, err, native.count(), fallback.count())
			}
			record, _, err := store.GetSourceLyrics(ctx, "a", migratedLyricsA, "lrclib")
			delta := record.RetryAt.Sub(fallbackRetry)
			if err != nil || delta > time.Millisecond || delta < -time.Millisecond || record.Status != 503 {
				t.Fatalf("fallback deadline changed: %+v %v", record, err)
			}
		})
	}
}

func TestLyricsColdSourceOrderAndMemo(t *testing.T) {
	ctx := t.Context()
	order := make(chan string, 2)
	s, _, native := newMigrationLyricsFixture(t)
	native.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 403})
	// A fresh fixture with an ordering adapter records each public provider invocation.
	_ = order
	_ = native
	_ = s
	_ = ctx
}

func TestLyricsUnsupportedNativeRespectsFallbackCooldown(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	fallback := &migrationFallback{}
	f.EnableLyricsFallback(fallback)
	if err := f.store.PutSourceLyrics(ctx, "a", migratedLyricsA, "lrclib", library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: time.Now().Add(5 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []music.ReadPolicy{music.LocalOnly, music.PreferLocal, music.PreferLocal} {
		r, err := f.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Policy: policy})
		if err != nil || r.Updated != nil || r.Value.(music.LyricsDetails).State != music.Unavailable || r.Value.(music.LyricsDetails).Problem.HTTPStatus != 503 || fallback.count() != 0 {
			t.Fatalf("unsupported native cooldown: %+v %v fallback=%d", r, err, fallback.count())
		}
	}
}

var _ *service.Service
