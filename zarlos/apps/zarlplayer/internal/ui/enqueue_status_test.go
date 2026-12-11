package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type enqueueFailureService struct{ driverService }

func (f *enqueueFailureService) Action(_ context.Context, a music.Action) error {
	f.actions = append(f.actions, a)
	return errors.New("enqueue failed")
}

func TestEnqueueStatusFromDispatchedTrackAndFooter(t *testing.T) {
	f := &driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{Title: "First", Artist: "First artist"}, {Title: "Long Night", Artist: "A"}}}}}
	d := remainingPagesDriver(t, f)
	d.key("enter")
	d.key("down")
	d.key("e")
	d.key("up")
	d.has("enqueued: A — Long Night")
	if len(f.actions) != 1 || f.actions[0].Track.Title != "Long Night" {
		t.Fatalf("action: %+v", f.actions)
	}
	d.key("e")
	d.has("enqueued: First artist — First")
}
func TestEnqueueFailureDoesNotClaimSuccess(t *testing.T) {
	f := &enqueueFailureService{driverService: driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{Title: "Long Night", Artist: "A"}}}}}}
	d := remainingPagesDriver(t, f)
	d.key("enter")
	d.key("e")
	d.has("enqueue failed")
	if strings.Contains(d.view(), "enqueued: A — Long Night") {
		t.Fatal("failure claimed enqueue success")
	}
}
func TestOtherActionCompletionNotEnqueued(t *testing.T) {
	f := &driverService{}
	d := remainingPagesDriver(t, f)
	for _, key := range []string{"+", "space"} {
		d.key(key)
		if strings.Contains(d.view(), "enqueued:") {
			t.Fatalf("%s completion falsely enqueued", key)
		}
	}
}
func TestEnqueueMetadataSanitizedAndClippedInBottomBar(t *testing.T) {
	f := &driverService{library: []music.Playlist{{ID: "playlist", Name: "Playlist", Tracks: []music.Track{{Artist: "A\x1b[31m\nArtist", Title: "Song\r\x1b[32m" + strings.Repeat("x", 200)}}}}}
	d := remainingPagesDriver(t, f)
	d.key("enter")
	d.key("e")
	lines := strings.Split(d.view(), "\n")
	footer := lines[len(lines)-1]
	if !strings.Contains(footer, "enqueued: A Artist — Song") || strings.ContainsAny(footer, "\x1b\r") || len([]rune(footer)) > 90 {
		t.Fatalf("unsafe bottom bar: %q", footer)
	}
}
