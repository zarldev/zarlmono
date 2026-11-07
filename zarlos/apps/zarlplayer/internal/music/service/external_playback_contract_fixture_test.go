package service_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func playbackPlaylistID(id string) string {
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("spotify:playlist:%x", sum[:11])
}

func putPlaybackPlaylist(t *testing.T, f *serviceFixture, id string, tracks []music.Track) {
	t.Helper()
	if err := f.store.Put(t.Context(), "a", music.Playlist{ID: playbackPlaylistID(id), Name: id, Tracks: tracks}); err != nil {
		t.Fatal(err)
	}
}

func awaitPlaybackObject(t *testing.T, f *serviceFixture, uri, title string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		rows, err := f.store.GetTrackMetadata(t.Context(), "a", []string{uri})
		if err != nil {
			t.Fatal(err)
		}
		if rows[uri].Track.Title == title {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("metadata not persisted: %+v", rows)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// playbackContractEngine produces a native verified observation after audio starts.
type playbackContractEngine struct {
	*fixtureEngine
	observed music.Track
}

func (e *playbackContractEngine) Play(ctx context.Context, track music.Track) error {
	if err := e.fixtureEngine.Play(ctx, track); err != nil {
		return err
	}
	e.mu.Lock()
	e.state.Track = music.CloneTrack(e.observed)
	e.mu.Unlock()
	return nil
}

// playbackAccountEngine models an identity authenticated by a real Connect call.
type playbackAccountEngine struct {
	*fixtureEngine
	account string
}

func (e *playbackAccountEngine) Connect(_ context.Context, _ string, _ func(music.AuthCode)) error {
	e.mu.Lock()
	e.state.Ready = true
	e.state.Account = e.account
	e.mu.Unlock()
	return nil
}
