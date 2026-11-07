package ui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func statusLibrary(deadline time.Time, cooldown bool) *retrievalUIService {
	s := &retrievalUIService{driverService: driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "One"}}}}
	s.set(music.COLLECTION, "saved", music.Result{Value: music.CollectionDetails{Playlists: s.library}, State: music.ReadState{State: music.Stale, RefreshProblem: &music.Problem{HTTPStatus: 429, RetryAt: deadline, RetryAfterPresent: !cooldown, FromCooldown: cooldown, Operation: "saved library", Status: "secret provider cause"}}})
	return s
}
func TestRequestStatusCountdownAndPriority(t *testing.T) {
	s := statusLibrary(time.Now().Add(2*time.Minute), false)
	d := publicSession(t, s)
	d.has("429", "saved library")
	d.key("enter")
	d.has("One")
	// Playback errors take precedence over a retained request diagnostic.
	s.playback.Error = "audio output disconnected"
	d.pulse()
	d.has("audio output disconnected")
}
func TestRequestDiagnosticOriginAndDetails(t *testing.T) {
	for _, cooldown := range []bool{false, true} {
		s := statusLibrary(time.Now().Add(2*time.Minute), cooldown)
		d := publicSession(t, s)
		d.has("429")
		retrievalMenu(d, 9)
		view := d.view()
		if cooldown && !strings.Contains(view, "cooldown") {
			t.Fatalf("missing cooldown detail: %s", view)
		}
		if !cooldown && !strings.Contains(view, "Retry-After") {
			t.Fatalf("missing header origin: %s", view)
		}
		if strings.Contains(view, "secret provider cause") {
			t.Fatalf("leaked raw cause: %s", view)
		}
	}
}
func TestRequestStatusFooterFullWidthAndArtistDetailsKey(t *testing.T) {
	s := statusLibrary(time.Now().Add(time.Hour), true)
	d := publicSession(t, s)
	for _, w := range []int{1, 5, 40, 80, 120} {
		d.resize(w, 20)
		rows := strings.Split(ansi.Strip(d.model.View().Content), "\n")
		if got := ansi.StringWidth(rows[19]); got != w {
			t.Fatalf("width %d: got %d footer %q", w, got, rows[19])
		}
		if w >= 80 && !strings.Contains(rows[19], "429") {
			t.Fatalf("missing status at width %d: %q", w, rows[19])
		}
	}
	d.resize(90, 25)
	retrievalMenu(d, 9)
	d.has("429")
}
func TestLibraryGlobalRequestStatusAndArtFooter(t *testing.T) {
	s := statusLibrary(time.Now().Add(120*time.Second), false)
	d := publicSession(t, s)
	d.has("429")
	before := len(s.requests(music.COLLECTION, "saved"))
	for range 5 {
		_ = d.view()
	}
	if got := len(s.requests(music.COLLECTION, "saved")); got != before {
		t.Fatalf("render caused Get: %d to %d", before, got)
	}
	d.key("enter")
	d.has("One")
}
