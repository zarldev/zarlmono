package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestBrowserUpdatedReplacesPeriodicPoll(t *testing.T) {
	updated := make(chan struct{})
	s := &retrievalUIService{}
	pending := music.Result{Value: music.CollectionDetails{Playlists: []music.Playlist{{ID: "one", Name: "One"}}}, State: music.ReadState{State: music.Pending}, Updated: updated}
	s.set(music.COLLECTION, "saved", pending)
	d := publicSession(t, s)
	initial := s.requests(music.COLLECTION, "saved")
	if len(initial) != 1 || initial[0].Policy != music.PreferLocal {
		t.Fatalf("initial Get policies: %v", initial)
	}
	for range 10 {
		d.pulse()
	}
	if got := len(s.requests(music.COLLECTION, "saved")); got != 1 {
		t.Fatalf("pending polled %d times", got)
	}
	ready := pending
	ready.State.State = music.Ready
	s.set(music.COLLECTION, "saved", ready)
	close(updated)
	realAsyncGetUpdatedChannels(t, d, s, music.COLLECTION, "saved", 1, "One")
	queries := s.requests(music.COLLECTION, "saved")
	if len(queries) != 2 || queries[1].Policy != music.PreferLocal {
		t.Fatalf("notification policy: %v", queries)
	}
	for range 10 {
		d.pulse()
	}
	if got := len(s.requests(music.COLLECTION, "saved")); got != 2 {
		t.Fatalf("closed channel spun: %d", got)
	}
	retrievalMenu(d, 2)
	queries = s.requests(music.COLLECTION, "saved")
	if len(queries) != 3 || queries[2].Policy != music.Revalidate {
		t.Fatalf("force policy: %v", queries)
	}
}

func TestBrowserOldViewNotificationIgnored(t *testing.T) {
	updated := make(chan struct{})
	s := &retrievalUIService{driverService: driverService{library: []music.Playlist{{ID: "one", Name: "One"}}}}
	s.set(music.COLLECTION, "saved", music.Result{Value: music.CollectionDetails{Playlists: s.library}, State: music.ReadState{State: music.Pending}, Updated: updated})
	d := publicSession(t, s)
	d.key("enter")
	if !strings.Contains(d.view(), "One") {
		t.Fatalf("did not navigate to playlist: %s", d.view())
	}
	before := len(s.requests(music.COLLECTION, "saved"))
	close(updated)
	for range 20 {
		d.pulse()
	}
	if got := len(s.requests(music.COLLECTION, "saved")); got != before {
		t.Fatalf("old view refreshed: %d -> %d", before, got)
	}
}
