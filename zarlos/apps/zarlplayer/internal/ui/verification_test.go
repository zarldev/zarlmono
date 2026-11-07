package ui_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// verificationService models provider results at the public Get boundary.
type verificationService struct {
	driverService
	result music.Result
	err    error
}

func (f *verificationService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION && id == "saved" {
		if f.err != nil {
			return music.Result{Value: f.result.Value}, music.ProblemError{Problem: music.Problem{Status: f.err.Error()}}
		}
		return f.result, nil
	}
	return f.driverService.Get(ctx, kind, id, q)
}

func verificationDriver(t *testing.T, f *verificationService) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := &driver{t: t, model: ui.NewModel(t.Context(), f, ui.Options{DataDir: t.TempDir()})}
	batch := d.model.Init()().(tea.BatchMsg)
	d.send(batch[0]())
	d.pulse()
	d.resize(100, 30)
	return d
}

func refreshVerificationLibrary(d *driver) {
	d.t.Helper()
	d.key("m")
	d.key("down")
	d.key("down")
	d.key("enter")
	d.key("esc")
}

func TestLibraryMessagesSurviveUnrelatedActions(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		err        error
	}{
		{"loading", "loading saved playlists…", errors.New("loading saved playlists…")},
		{"failure", "rootlist unavailable", errors.New("rootlist unavailable")},
		{"empty", "no saved playlists", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &verificationService{driverService: driverService{playback: music.Playback{Ready: true}}, result: music.Result{Value: music.CollectionDetails{}}, err: tc.err}
			d := verificationDriver(t, f)
			d.key("space") // Transport action completes against the provider snapshot.
			lines := strings.Split(d.view(), "\n")
			found := false
			for _, line := range lines {
				found = found || strings.Contains(line, tc.want)
			}
			if !found {
				t.Fatalf("library message lost after action: %q, want %q", d.view(), tc.want)
			}
			if strings.Contains(d.view(), "0 saved playlists") {
				t.Fatal("empty count used in place of a library state")
			}
		})
	}
}

func TestLibraryStateTransitions(t *testing.T) {
	f := &verificationService{result: music.Result{Value: music.CollectionDetails{}}, err: errors.New("connect or unlock via m menu to load saved playlists")}
	d := verificationDriver(t, f)
	d.has("connect or unlock via m menu")
	f.playback.Ready = true
	for _, result := range []struct {
		err     error
		library []music.Playlist
	}{
		{err: errors.New("loading saved playlists…")},
		{err: errors.New("rootlist unavailable")},
		{},
		{library: []music.Playlist{{ID: "one", Name: "Saved CASE"}}},
	} {
		f.err = result.err
		f.result = music.Result{Value: music.CollectionDetails{Playlists: result.library}}
		refreshVerificationLibrary(d)
		want := "no saved playlists"
		if result.err != nil {
			want = result.err.Error()
		}
		if len(result.library) > 0 {
			want = "Saved CASE"
		}
		d.has(want)
	}
}

func TestHeadingAndKeyHintCase(t *testing.T) {
	f := &driverService{library: []music.Playlist{{ID: "spotify:playlist:one", Name: "One", Tracks: []music.Track{{URI: "spotify:track:one", Title: "One"}}}}, playback: music.Playback{Ready: true}}
	d := newDriver(t, f, ui.Options{})
	d.resize(100, 30)
	for _, art := range []bool{false, true} {
		if art {
			d.key("f")
		}
		lines := strings.Split(strings.ToLower(d.view()), "\n")
		for _, line := range lines[:8] {
			for _, label := range []string{"artwork", "song details", "spectrum"} {
				if strings.Contains(line, label) {
					t.Fatalf("redundant %q label in art=%t", label, art)
				}
			}
		}
	}
	d.key("f")
	d.key("enter") // Browse a playlist so s opens saved search, not the home filter.
	for _, tc := range []struct {
		want string
		keys []string
	}{
		{"saved search (Enter to query cache)", []string{"s"}},
		{"open spotify uri", []string{"m", "down", "down", "down", "down", "enter"}},
		{"connect · vault passphrase", []string{"m", "enter"}},
		{"help", []string{"h"}},
	} {
		// Each panel starts from the browsed page to avoid preserving child-menu focus.
		panel := newDriver(t, f, ui.Options{})
		panel.resize(100, 30)
		panel.key("enter")
		for _, key := range tc.keys {
			panel.key(key)
		}
		panel.has(tc.want)
	}
	// A valid confirmed passphrase opens authorization before the asynchronous
	// connection result arrives. Do not run that command in this bounded driver.
	auth := newDriver(t, f, ui.Options{})
	auth.resize(100, 30)
	auth.key("m")
	auth.key("enter")
	auth.key("a")
	auth.key("enter")
	auth.key("a")
	auth.send(tea.KeyPressMsg{Code: uv.KeyEnter})
	auth.has("connect · authorization")
	auth.key("esc")
	d.key("h")
	for range 100 {
		d.key("pgdown")
	}
	d.has("q is Queue, never quit")
}
