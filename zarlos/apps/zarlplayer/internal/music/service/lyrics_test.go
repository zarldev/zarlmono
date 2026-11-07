package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestLyricsCacheCopiesAndIdentity(t *testing.T) {
	ctx := t.Context()
	s, store, e := newMigrationLyricsFixture(t)
	for _, uri := range []string{"", "spotify:album:0123456789012345678901", "spotify:track:bad", "spotify:track:012345678901234567890!"} {
		if _, err := s.Lyrics(ctx, uri); !errors.Is(err, music.ErrLyricsInvalid) {
			t.Fatalf("invalid %q: %v", uri, err)
		}
	}
	first, err := s.Lyrics(ctx, migratedLyricsA)
	if err != nil || first.Lines[0].Text != "MiXeD CaSe" || !first.Synced {
		t.Fatalf("first: %+v %v", first, err)
	}
	first.Lines[0].Text = "changed"
	e.respond(music.Lyrics{TrackURI: migratedLyricsB, Lines: []music.LyricLine{{Text: "second"}}}, nil)
	if _, err := s.Lyrics(ctx, migratedLyricsB); err != nil {
		t.Fatal(err)
	}
	again, err := s.Lyrics(ctx, migratedLyricsA)
	if err != nil || again.Lines[0].Text != "MiXeD CaSe" || e.count() != 2 {
		t.Fatalf("cache: %+v %v count=%d", again, err, e.count())
	}
	e.fixtureEngine.mu.Lock()
	e.state.Account = "other"
	e.fixtureEngine.mu.Unlock()
	if _, err := s.Lyrics(ctx, migratedLyricsA); !errors.Is(err, service.ErrLibraryNotConnected) {
		t.Fatalf("mismatch: %v", err)
	}
	e.fixtureEngine.mu.Lock()
	e.state.Account = "a"
	e.fixtureEngine.mu.Unlock()
	mismatch := service.New(ctx, store, e, t.TempDir(), "other")
	t.Cleanup(func() { _ = mismatch.Close() })
	if _, err := mismatch.Lyrics(ctx, migratedLyricsA); !errors.Is(err, service.ErrLibraryNotConnected) {
		t.Fatalf("configured mismatch: %v", err)
	}
	if e.count() != 2 {
		t.Fatalf("unexpected native calls: %d", e.count())
	}
}

func TestLyricsNoFallbackAndCooldown(t *testing.T) {
	ctx := t.Context()
	plain := newServiceFixture(t)
	if _, err := plain.Lyrics(ctx, migratedLyricsA); !errors.Is(err, music.ErrLyricsUnsupported) {
		t.Fatalf("no native provider: %v", err)
	}
	s, store, e := newMigrationLyricsFixture(t)
	e.respond(music.Lyrics{}, music.ErrLyricsUnavailable)
	for range 2 {
		if _, err := s.Lyrics(ctx, migratedLyricsA); !errors.Is(err, music.ErrLyricsUnavailable) {
			t.Fatalf("unavailable: %v", err)
		}
	}
	if e.count() != 1 {
		t.Fatalf("negative cache calls=%d", e.count())
	}
	e.respond(music.Lyrics{}, &music.LyricsHTTPError{Status: 429, RetryAfter: 2 * time.Minute})
	if _, err := s.Lyrics(ctx, migratedLyricsA); !errors.Is(err, music.ErrLyricsUnavailable) || e.count() != 1 {
		t.Fatalf("durable unavailable: %v calls=%d", err, e.count())
	}
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "unavailable", RetryAt: time.Now().Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	// A new service clears the in-memory memo while retaining the durable record.
	dir := t.TempDir()
	fresh := service.New(ctx, store, e, dir, "a")
	t.Cleanup(func() { _ = fresh.Close() })
	for range 2 {
		var httpErr *music.LyricsHTTPError
		_, err := fresh.Lyrics(ctx, migratedLyricsA)
		if !errors.As(err, &httpErr) || httpErr.Status != 429 {
			t.Fatalf("429: %v", err)
		}
	}
	if e.count() != 2 {
		t.Fatalf("429 cooldown calls=%d", e.count())
	}
	record, found, err := store.GetLyrics(ctx, "a", migratedLyricsA)
	if err != nil || !found || record.RetryAt.Before(time.Now().Add(110*time.Second)) || record.RetryAt.After(time.Now().Add(130*time.Second)) {
		t.Fatalf("429 retry policy: %+v found=%v err=%v", record, found, err)
	}
	for _, tc := range []struct {
		name     string
		failure  error
		expected time.Duration
	}{
		{"unauthorized", music.LyricsHTTPError{Status: 401}, 5 * time.Minute},
		{"transient", errors.New("temporary"), time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other, saved, native := newMigrationLyricsFixture(t)
			native.respond(music.Lyrics{}, tc.failure)
			before := time.Now()
			_, _ = other.Lyrics(t.Context(), migratedLyricsA)
			record, found, err := saved.GetLyrics(t.Context(), "a", migratedLyricsA)
			if err != nil || !found || record.RetryAt.Before(before.Add(tc.expected-time.Second)) || record.RetryAt.After(time.Now().Add(tc.expected+time.Second)) {
				t.Fatalf("retry policy: %+v found=%v err=%v", record, found, err)
			}
		})
	}
}

func TestLyricsSharedFlightCancelAndAudio(t *testing.T) {
	ctx := t.Context()
	s, _, e := newMigrationLyricsFixture(t)
	e.entered = make(chan struct{}, 1)
	e.release = make(chan struct{})
	e.fixtureEngine.mu.Lock()
	e.state.Playing = true
	e.fixtureEngine.mu.Unlock()
	caller, cancel := context.WithCancel(ctx)
	defer cancel()
	first := make(chan error, 1)
	go func() { _, err := s.Lyrics(caller, migratedLyricsA); first <- err }()
	select {
	case <-e.entered:
	case <-time.After(time.Second):
		t.Fatal("worker not started")
	}
	second := make(chan error, 1)
	go func() { _, err := s.Lyrics(ctx, migratedLyricsA); second <- err }()
	// The second caller must remain pending until the shared worker is released.
	select {
	case err := <-second:
		t.Fatalf("second returned before release: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-first:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("caller not canceled")
	}
	audio := make(chan error, 1)
	go func() { audio <- s.Action(ctx, music.Action{Kind: "pause"}) }()
	select {
	case err := <-audio:
		if err != nil || s.Snapshot().Playing {
			t.Fatalf("pause while lyrics blocked: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("audio action blocked by lyrics")
	}
	close(e.release)
	select {
	case err := <-second:
		if err != nil {
			t.Fatalf("second: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("second stuck")
	}
	if e.count() != 1 {
		t.Fatalf("flight count=%d", e.count())
	}
}

func TestLyricsCloseJoinsWorkerAndResponseBound(t *testing.T) {
	ctx := t.Context()
	s, _, e := newMigrationLyricsFixture(t)
	e.entered = make(chan struct{}, 1)
	e.release = make(chan struct{})
	result := make(chan error, 1)
	go func() { _, err := s.Lyrics(ctx, migratedLyricsA); result <- err }()
	select {
	case <-e.entered:
	case <-time.After(time.Second):
		t.Fatal("worker not started")
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not join")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, service.ErrLibraryNotConnected) {
			t.Fatalf("close result: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("caller stuck")
	}
	if _, err := s.Lyrics(ctx, migratedLyricsA); !errors.Is(err, context.Canceled) {
		t.Fatalf("after close: %v", err)
	}
	other, _, native := newMigrationLyricsFixture(t)
	native.respond(music.Lyrics{TrackURI: migratedLyricsA, Lines: []music.LyricLine{{Text: strings.Repeat("X", 3<<20)}}}, nil)
	v, err := other.Lyrics(ctx, migratedLyricsA)
	if err != nil || len(v.Lines) == 0 || len(v.Lines[0].Text) >= 3<<20 {
		t.Fatalf("oversized response: size=%d err=%v", len(v.Lines), err)
	}
}
