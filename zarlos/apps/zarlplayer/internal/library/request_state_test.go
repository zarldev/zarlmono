package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
)

func TestRequestStateDurableIsolationAndDeadline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	deadline := time.Now().Add(2 * time.Hour).UTC()
	if err = s.PutRequestState(ctx, "a", "spotify-library:saved", "artists", 429, deadline); err != nil {
		t.Fatal(err)
	}
	if err = s.PutRequestState(ctx, "a", "spotify-library:saved", "artists", 503, time.Now().Add(time.Minute)); err != nil {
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
	status, retry, found, err := s.RequestState(ctx, "a", "spotify-library:saved", "artists")
	if err != nil || !found || status != 429 || !retry.Equal(deadline) {
		t.Fatalf("state: %d %v %v %v", status, retry, found, err)
	}
	for _, pair := range [][2]string{{"b", "artists"}, {"a", "albums"}} {
		_, _, found, err = s.RequestState(ctx, pair[0], "spotify-library:saved", pair[1])
		if err != nil || found {
			t.Fatalf("leaked state: %v %v", found, err)
		}
	}
	if err = s.ClearRequestState(ctx, "a", "spotify-library:saved", "artists"); err != nil {
		t.Fatal(err)
	}
	_, _, found, err = s.RequestState(ctx, "a", "spotify-library:saved", "artists")
	if err != nil || found {
		t.Fatalf("clear: %v %v", found, err)
	}
}
