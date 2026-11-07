package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestArtistGetProblemStatusOriginAndAbsoluteDeadline(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	deadline := now.Add(2 * time.Hour)
	id := "spotify:artist:private"
	for _, cooldown := range []bool{false, true} {
		t.Run(map[bool]string{false: "server", true: "cooldown"}[cooldown], func(t *testing.T) {
			problem := &music.Problem{HTTPStatus: 429, RetryAt: deadline, RetryAfterPresent: true, Operation: "artist albums", Status: "secret raw cause", FromCooldown: cooldown}
			s := &retrievalUIService{driverService: driverService{collections: music.Collections{Artists: []music.SavedItem{{ID: id, Name: "Private artist"}}, ArtistState: "ready"}}}
			s.set(music.ARTIST, id, music.Result{Value: music.ArtistDetails{Albums: music.AlbumPage{ArtistURI: id, Albums: []music.SavedItem{{ID: "album-one", Name: "Cached album"}}, Complete: true}}, State: music.ReadState{State: music.Ready, RefreshProblem: problem}})
			d := publicSession(t, s)
			d.key("right")
			d.key("enter")
			view := d.view()
			for _, part := range []string{"Cached album", "429", "artist albums", "retry 120m00s"} {
				if !strings.Contains(view, part) {
					t.Fatalf("missing %q: %s", part, view)
				}
			}
			if strings.Contains(view, id) || strings.Contains(view, problem.Status) {
				t.Fatalf("unsafe status: %s", view)
			}
			if cooldown && !strings.Contains(view, "cooldown") {
				t.Fatalf("missing local origin: %s", view)
			}
			if !cooldown && !strings.Contains(view, "server") {
				t.Fatalf("missing server origin: %s", view)
			}
			if len(s.requests(music.ARTIST, id)) != 1 {
				t.Fatalf("artist Get count: %d", len(s.requests(music.ARTIST, id)))
			}
		})
	}
}

func TestCollectionGetPendingProblemPreservesCachedColumns(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	cached := music.Collections{Artists: []music.SavedItem{{ID: "artist-one", Name: "Cached artist"}}, Albums: []music.SavedItem{{ID: "album-one", Name: "Cached album"}}, ArtistState: "ready", AlbumState: "ready"}
	s := &retrievalUIService{}
	s.set(music.COLLECTION, "saved", music.Result{Value: music.CollectionDetails{Collections: cached}, State: music.ReadState{State: music.Pending, RefreshProblem: &music.Problem{HTTPStatus: 429, RetryAt: now.Add(2 * time.Hour), Operation: "saved library", FromCooldown: true, Status: "secret raw cause"}}})
	d := publicSession(t, s)
	view := d.view()
	for _, part := range []string{"Cached artist", "Cached album", "saved library", "429", "cooldown"} {
		if !strings.Contains(view, part) {
			t.Fatalf("missing %q: %s", part, view)
		}
	}
	if strings.Contains(view, "secret raw cause") || strings.Contains(view, "Retry-After") {
		t.Fatalf("unsafe origin: %s", view)
	}
	if len(s.requests(music.COLLECTION, "saved")) != 1 {
		t.Fatalf("Get count: %d", len(s.requests(music.COLLECTION, "saved")))
	}
}

func TestRequestStatusFromProblemDefaultAndAbsent(t *testing.T) {
	s := &retrievalUIService{}
	s.set(music.COLLECTION, "saved", music.Result{Value: music.CollectionDetails{Collections: music.Collections{ArtistState: "ready"}}, State: music.ReadState{State: music.Ready}})
	d := publicSession(t, s)
	if strings.Contains(d.view(), "429") {
		t.Fatalf("nil problem showed request failure: %s", d.view())
	}
	s.set(music.COLLECTION, "saved", music.Result{Value: music.CollectionDetails{}, State: music.ReadState{State: music.Pending, RefreshProblem: &music.Problem{HTTPStatus: 429}}})
	retrievalMenu(d, 2)
	if !strings.Contains(d.view(), "429") || strings.Contains(d.view(), "Retry-After") {
		t.Fatalf("absent header mapping: %s", d.view())
	}
}
