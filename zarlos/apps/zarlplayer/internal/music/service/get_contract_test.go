package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestGetAlbumLocalPartialAndPersistedProjection(t *testing.T) {
	ctx := t.Context()
	f := newServiceFixture(t)
	fixture := externalAlbumFixture()
	fixture.Tracks[0].Label = "Actual label"
	fixture.Tracks[0].Released = "2021-02"
	fixture.FetchedAt = time.Now()
	if err := f.store.Put(ctx, "a", fixture); err != nil {
		t.Fatal(err)
	}
	r, err := f.Get(ctx, music.ALBUM, externalAlbum, music.Query{Policy: music.LocalOnly, Parts: music.Metadata | music.Tracks})
	if err != nil {
		t.Fatal(err)
	}
	a := r.Value.(music.Album)
	if a.Label != "Actual label" || a.Released != "2021-02" || a.ImageURL != fixture.Tracks[0].ImageURL {
		t.Fatalf("lost stored context: %+v", a)
	}
	if r.State.State != music.Ready || r.Updated != nil {
		t.Fatalf("unexpected state: %+v", r)
	}
}

func TestGetAlbumSWRNotifiesAfterCommitAndFailureStops(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[failure], func(t *testing.T) {
			ctx := t.Context()
			f := newServiceFixture(t)
			fixture := externalAlbumFixture()
			fixture.FetchedAt = time.Now().Add(-time.Hour)
			fixture.NextCheck = time.Now().Add(-time.Minute)
			if err := f.store.Put(ctx, "a", fixture); err != nil {
				t.Fatal(err)
			}
			entered := make(chan struct{})
			release := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			f.engine.resolve = func(ctx context.Context, _ string) (music.Playlist, error) {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return music.Playlist{}, ctx.Err()
				}
				if failure {
					return music.Playlist{}, errors.New("secret provider error")
				}
				next := externalAlbumFixture()
				next.Name = "New"
				return next, nil
			}
			q := music.Query{Parts: music.Metadata | music.Tracks}
			initial, err := f.Get(ctx, music.ALBUM, externalAlbum, q)
			if err != nil || initial.State.State != music.Pending || initial.Updated == nil || initial.Value.(music.Album).Name != fixture.Name {
				t.Fatalf("initial %+v %v", initial, err)
			}
			<-entered
			select {
			case <-initial.Updated:
				t.Fatal("premature notification")
			default:
			}
			close(release)
			select {
			case <-initial.Updated:
			case <-time.After(3 * time.Second):
				t.Fatal("notification blocked")
			}
			fresh, err := f.Get(ctx, music.ALBUM, externalAlbum, q)
			if err != nil || fresh.Updated != nil {
				t.Fatalf("second %+v %v", fresh, err)
			}
			if failure {
				if fresh.State.State != music.Stale || fresh.State.RefreshProblem == nil || fresh.Value.(music.Album).Name != fixture.Name || f.engine.calls.Load() != 1 {
					t.Fatalf("stale %+v calls=%d", fresh, f.engine.calls.Load())
				}
			} else if fresh.State.State != music.Ready || fresh.Value.(music.Album).Name != "New" || f.engine.calls.Load() != 1 {
				t.Fatalf("fresh %+v calls=%d", fresh, f.engine.calls.Load())
			}
		})
	}
}
