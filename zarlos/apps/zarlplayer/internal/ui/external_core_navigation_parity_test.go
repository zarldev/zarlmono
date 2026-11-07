package ui_test

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// navigationParityService keeps refresh results at the public Get boundary.
type navigationParityService struct {
	driverService
	playlists map[string]music.Playlist
}

func (s *navigationParityService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.PLAYLIST {
		s.opens = append(s.opens, id)
		return music.Result{Value: music.PlaylistDetails{Playlist: s.playlists[id]}, State: music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}}, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}

func navigationParityDriver(t *testing.T, s *navigationParityService) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := ui.NewModel(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	d := &driver{t: t, model: m, service: &s.driverService}
	d.resize(100, 30)
	batch, ok := m.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing library command")
	}
	d.send(batch[0]())
	return d
}

func parityMenu(t *testing.T, d *driver, index int) tea.Cmd {
	t.Helper()
	return selectMenu(t, d, index)
}

func TestNavigationAndInputFocus(t *testing.T) {
	s := &navigationParityService{driverService: driverService{library: []music.Playlist{{ID: "id", Name: "Favorites"}}}, playlists: map[string]music.Playlist{"id": {ID: "id", Name: "Favorites", Tracks: []music.Track{{URI: "x", Title: "Long Night"}}}}}
	d := navigationParityDriver(t, s)
	cmd := d.send(keyPress("enter"))
	if cmd == nil {
		t.Fatal("open command absent")
	}
	d.send(cmd())
	d.has("tracks", "Favorites")
	d.send(keyPress("f"))
	d.has("░░░")
	d.send(keyPress("esc"))
	if strings.Contains(d.view(), "░░░") {
		t.Fatal("art not closed")
	}
	d.send(keyPress("s"))
	d.send(keyPress("q"))
	d.send(keyPress("f"))
	d.has("qf")
	cmd = d.send(keyPress("enter"))
	if cmd == nil {
		t.Fatal("search command absent")
	}
	d.send(cmd())
	if len(s.searches) != 1 || s.searches[0] != "qf" {
		t.Fatalf("searches: %v", s.searches)
	}
	d.has("Found")
}

func TestPlaylistIDAndPollPreservesOccurrence(t *testing.T) {
	s := &navigationParityService{driverService: driverService{library: []music.Playlist{{ID: "one", Name: "Same"}, {ID: "two", Name: "Same"}}}, playlists: map[string]music.Playlist{
		"one": {ID: "one", Name: "Wrong", Tracks: []music.Track{{URI: "wrong", Title: "Wrong"}}},
		"two": {ID: "two", Name: "Same", Tracks: []music.Track{{URI: "x", Title: "X"}, {URI: "a", Title: "A first"}, {URI: "a", Title: "A second"}, {URI: "z", Title: "Z"}}},
	}}
	d := navigationParityDriver(t, s)
	d.send(keyPress("down"))
	cmd := d.send(keyPress("enter"))
	if cmd == nil {
		t.Fatal("open command absent")
	}
	d.send(cmd())
	if len(s.opens) != 1 || s.opens[0] != "two" {
		t.Fatalf("playlist ID: %v", s.opens)
	}
	d.send(keyPress("down"))
	d.send(keyPress("down"))
	d.has("A second")
	// An idle timer must not request a refresh; explicit menu refresh must.
	before := len(s.opens)
	d.pulse()
	if len(s.opens) != before {
		t.Fatal("idle tick polled playlist")
	}
	cmd = parityMenu(t, d, 2)
	if cmd == nil {
		t.Fatal("refresh command absent")
	}
	s.playlists["two"] = music.Playlist{ID: "two", Name: "Same", Tracks: []music.Track{{URI: "a", Title: "A first"}, {URI: "b", Title: "B"}, {URI: "a", Title: "A second"}}}
	d.send(cmd())
	if len(s.opens) != before+1 || s.opens[len(s.opens)-1] != "two" {
		t.Fatalf("refresh IDs: %v", s.opens)
	}
	d.send(keyPress("esc"))
	cmd = d.send(keyPress("e"))
	if cmd == nil {
		t.Fatal("selection lost after poll")
	}
	d.send(cmd())
	if len(s.actions) != 1 || s.actions[0].Track.Title != "A second" {
		t.Fatalf("occurrence: %+v", s.actions)
	}
	// A refresh from the previous view must not replace this playlist.
	cmd = parityMenu(t, d, 2)
	if cmd == nil {
		t.Fatal("second refresh absent")
	}
	stale := cmd()
	d.send(keyPress("esc"))
	d.send(keyPress("backspace"))
	d.send(keyPress("up"))
	open := d.send(keyPress("enter"))
	if open == nil {
		t.Fatal("other playlist open absent")
	}
	d.send(open())
	d.send(stale)
	if !strings.Contains(d.view(), "Wrong") || len(s.opens) == 0 || s.opens[len(s.opens)-1] != "one" {
		t.Fatalf("stale poll changed view: %s", d.view())
	}
}

type navigationParityAuth struct {
	driverService
	entered  chan context.Context
	callback chan music.AuthCode
}

func (*navigationParityAuth) PasswordlessSession() bool { return true }
func (s *navigationParityAuth) Connect(ctx context.Context, _ string, cb func(music.AuthCode)) error {
	select {
	case s.entered <- ctx:
	case <-ctx.Done():
		return ctx.Err()
	}
	code := music.AuthCode{Code: "secret"}
	cb(code)
	select {
	case s.callback <- code:
	case <-ctx.Done():
		return ctx.Err()
	}
	<-ctx.Done()
	// A callback racing with cancellation belongs to the obsolete generation.
	cb(music.AuthCode{Code: "late"})
	return ctx.Err()
}
func TestAuthCancelAndGeneration(t *testing.T) {
	s := &navigationParityAuth{entered: make(chan context.Context, 1), callback: make(chan music.AuthCode, 1)}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := ui.NewModel(t.Context(), s, ui.Options{DataDir: t.TempDir()})
	d := &driver{t: t, model: m}
	d.resize(100, 30)
	cmd := parityMenu(t, d, 0)
	if cmd == nil {
		t.Fatal("connect command absent")
	}
	finished := make(chan tea.Msg, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		finished <- cmd()
	}()
	t.Cleanup(func() {
		d.send(keyPress("esc"))
		<-joined
	})
	// Both callback delivery and cancellation are synchronized through owned channels.
	var ctx context.Context
	select {
	case ctx = <-s.entered:
	case <-t.Context().Done():
		t.Fatal("connect did not start")
	}
	select {
	case code := <-s.callback:
		if code.Code != "secret" {
			t.Fatalf("auth callback: %+v", code)
		}
	case <-t.Context().Done():
		t.Fatal("auth callback absent")
	}
	d.has("connect")
	d.send(keyPress("esc"))
	select {
	case <-ctx.Done():
	case <-t.Context().Done():
		t.Fatal("auth context not canceled")
	}
	var late tea.Msg
	select {
	case late = <-finished:
	case <-t.Context().Done():
		t.Fatal("connect worker did not stop")
	}
	d.send(late)
	if strings.Contains(d.view(), "secret") || strings.Contains(d.view(), "late") {
		t.Fatal("late auth leaked")
	}
	// A new generation remains usable after the old completion was delivered.
	next := parityMenu(t, d, 0)
	if next == nil {
		t.Fatal("new auth generation absent")
	}
	second := make(chan tea.Msg, 1)
	secondJoined := make(chan struct{})
	go func() {
		defer close(secondJoined)
		second <- next()
	}()
	t.Cleanup(func() {
		d.send(keyPress("esc"))
		<-secondJoined
	})
	var secondCtx context.Context
	select {
	case secondCtx = <-s.entered:
	case <-t.Context().Done():
		t.Fatal("new auth generation did not connect")
	}
	select {
	case code := <-s.callback:
		if code.Code != "secret" {
			t.Fatalf("new auth callback: %+v", code)
		}
	case <-t.Context().Done():
		t.Fatal("new auth callback absent")
	}
	d.send(keyPress("esc"))
	select {
	case <-secondCtx.Done():
	case <-t.Context().Done():
		t.Fatal("new auth context not canceled")
	}
	select {
	case late = <-second:
	case <-t.Context().Done():
		t.Fatal("new connect worker did not stop")
	}
	d.send(late)
	if strings.Contains(d.view(), "secret") || strings.Contains(d.view(), "late") {
		t.Fatal("canceled generation leaked")
	}
}

func TestSearchGenerationAndFocus(t *testing.T) {
	s := &navigationParityService{driverService: driverService{library: []music.Playlist{{ID: "id", Name: "Initial"}}}, playlists: map[string]music.Playlist{"id": {ID: "id", Name: "Initial", Tracks: []music.Track{{URI: "original", Title: "Original"}}}, "x": {ID: "x", Name: "Destination", Tracks: []music.Track{{URI: "fresh", Title: "Fresh"}}}}}
	d := navigationParityDriver(t, s)
	open := d.send(keyPress("enter"))
	if open == nil {
		t.Fatal("initial open absent")
	}
	d.send(open())
	d.send(keyPress("s"))
	d.send(keyPress("n"))
	d.send(keyPress("q"))
	d.has("nq")
	search := d.send(keyPress("enter"))
	if search == nil {
		t.Fatal("search absent")
	}
	stale := search()
	parityMenu(t, d, 4)
	d.send(keyPress("x"))
	next := d.send(keyPress("enter"))
	if next == nil {
		t.Fatal("open absent")
	}
	d.send(stale)
	if strings.Contains(d.view(), "Found") || strings.Contains(d.view(), "cached tracks") {
		t.Fatalf("late search hijacked view: %s", d.view())
	}
	d.has("Original") // The pending open has not completed; stale search leaves the original track view intact.
	d.send(next())
	d.has("Destination", "Fresh")
	if len(s.searches) != 1 || s.searches[0] != "nq" || len(s.opens) != 2 || s.opens[1] != "x" {
		t.Fatalf("requests searches=%v opens=%v", s.searches, s.opens)
	}
}
