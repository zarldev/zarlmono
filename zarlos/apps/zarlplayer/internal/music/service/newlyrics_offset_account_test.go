package service_test

import (
	"errors"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestSetLyricsOffsetForAccountRejectsStaleIdentityWithoutPreferences(t *testing.T) {
	ctx := t.Context()
	f := newOffsetLyricsFixture(t)
	for _, tc := range []struct {
		name, expected, snapshot string
	}{
		{"stale writer", "b", "a"},
		{"engine changed", "a", "b"},
		{"engine unknown", "a", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.engine.mu.Lock()
			f.engine.state.Account = tc.snapshot
			f.engine.mu.Unlock()
			if err := f.SetLyricsOffsetForAccount(ctx, tc.expected, offsetLyricsURI, "spotify", 250); !errors.Is(err, service.ErrLibraryNotConnected) {
				t.Fatalf("expected disconnected identity, got %v", err)
			}
			for _, account := range []string{"a", "b"} {
				if value, found, err := f.store.GetLyricsOffset(ctx, account, offsetLyricsURI, "spotify"); err != nil || found {
					t.Fatalf("preference for %s: %d %v %v", account, value, found, err)
				}
			}
		})
	}
}

func TestSetLyricsOffsetForAccountKeepsSourceScoped(t *testing.T) {
	ctx := t.Context()
	f := newOffsetLyricsFixture(t)
	if err := f.store.PutLyricsOffset(ctx, "a", offsetLyricsURI, "lrclib", 110); err != nil {
		t.Fatal(err)
	}
	if err := f.SetLyricsOffsetForAccount(ctx, "a", offsetLyricsURI, "spotify", -240); err != nil {
		t.Fatal(err)
	}
	if value, found, err := f.store.GetLyricsOffset(ctx, "a", offsetLyricsURI, "spotify"); err != nil || !found || value != -240 {
		t.Fatalf("spotify preference: %d %v %v", value, found, err)
	}
	if value, found, err := f.store.GetLyricsOffset(ctx, "a", offsetLyricsURI, "lrclib"); err != nil || !found || value != 110 {
		t.Fatalf("lrclib preference: %d %v %v", value, found, err)
	}
	if err := f.SetLyricsOffsetForAccount(ctx, "a", offsetLyricsURI, "lrclib", 200); !errors.Is(err, music.ErrInvalidRef) {
		t.Fatalf("unselected source accepted: %v", err)
	}
}

func TestLyricsOffsetPublicationIsPerService(t *testing.T) {
	first := newOffsetLyricsFixture(t)
	second := newOffsetLyricsFixture(t)
	// Independent services may publish preferences concurrently without sharing storage.
	result := make(chan error, 2)
	ctx := t.Context()
	for _, f := range []*serviceFixture{first, second} {
		go func() { result <- f.SetLyricsOffset(ctx, offsetLyricsURI, "spotify", 200) }()
	}
	var writeErr error
	for range 2 {
		if err := <-result; err != nil {
			writeErr = err
		}
	}
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	for _, f := range []*serviceFixture{first, second} {
		if got, set, err := f.store.GetLyricsOffset(t.Context(), "a", offsetLyricsURI, "spotify"); err != nil || !set || got != 200 {
			t.Fatalf("independent publication: %d %v %v", got, set, err)
		}
	}
}
