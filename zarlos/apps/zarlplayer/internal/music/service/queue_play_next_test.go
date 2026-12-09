package service_test

import (
	"slices"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestPlayNextPreservesPlaybackAndQueueOrder(t *testing.T) {
	for _, mode := range []string{"playing", "paused"} {
		t.Run(mode, func(t *testing.T) {
			s := newServiceFixture(t)
			ctx := t.Context()
			first := music.Track{URI: "spotify:track:0123456789ABCDEFGHIJKL", Title: "Current"}
			second := music.Track{URI: "spotify:track:0123456789ABCDEFGHIJKM", Title: "Context next"}
			queued := music.Track{URI: "spotify:track:0123456789ABCDEFGHIJKN", Title: "Queued", Artists: []music.Artist{{Name: "Artist"}}}
			last := music.Track{URI: "spotify:track:0123456789ABCDEFGHIJKO", Title: "Last queued"}
			next := music.Track{URI: "spotify:track:0123456789ABCDEFGHIJKP", Title: "Play next"}
			putPlaybackPlaylist(t, s, "queue-order", []music.Track{first, second})
			if _, err := s.PlayEntity(ctx, music.PLAYLIST, playbackPlaylistID("queue-order"), music.PlayOptions{}); err != nil {
				t.Fatal(err)
			}
			if mode == "paused" {
				if err := s.Action(ctx, music.Action{Kind: "pause"}); err != nil {
					t.Fatal(err)
				}
			}
			before := s.Snapshot()
			for _, action := range []music.Action{
				{Kind: "enqueue", Track: queued},
				{Kind: "enqueue", Track: last},
				{Kind: "play-next", Track: queued}, // Duplicate entries remain separate additions.
				{Kind: "play-next", Track: next},
			} {
				if err := s.Action(ctx, action); err != nil {
					t.Fatal(err)
				}
			}
			state := s.Snapshot()
			if state.Track.URI != before.Track.URI || state.Generation != before.Generation || state.Playing != before.Playing || state.PositionMS != before.PositionMS {
				t.Fatalf("queue action changed current playback: before=%+v after=%+v", before, state)
			}
			want := []string{next.URI, queued.URI, queued.URI, last.URI}
			var got []string
			for _, track := range state.Queue {
				got = append(got, track.URI)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("queue order: got %v, want %v", got, want)
			}
			state.Queue[1].Artists[0].Name = "changed snapshot"
			if s.Snapshot().Queue[1].Artists[0].Name != "Artist" {
				t.Fatal("queue snapshot aliases service state")
			}
			for _, uri := range append(want, second.URI) {
				if err := s.Action(ctx, music.Action{Kind: "next"}); err != nil {
					t.Fatal(err)
				}
				if got := s.Snapshot().Track.URI; got != uri {
					t.Fatalf("next track: got %s, want %s", got, uri)
				}
			}
			if queue := s.Snapshot().Queue; len(queue) != 0 {
				t.Fatalf("consumed additions remain: %+v", queue)
			}
		})
	}
}
