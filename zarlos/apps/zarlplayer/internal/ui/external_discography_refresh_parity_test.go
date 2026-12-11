package ui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// discographyParityService keeps provider replies controllable until a held Tea
// command is executed; the UI never sees a fabricated private message.
type discographyParityService struct {
	driverService
	queries []struct {
		id    string
		query music.Query
	}
	albums       map[string][]music.SavedItem
	entered      chan struct{}
	finish       chan error
	stopped      chan struct{}
	libraryCalls int
}

func (s *discographyParityService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind != music.ARTIST {
		if kind == music.COLLECTION {
			s.libraryCalls++
		}
		return s.driverService.Get(ctx, kind, id, q)
	}
	// The session also reads the highlighted artist's metadata for its preview.
	// It is not an album-page request and must not mutate paging bookkeeping.
	if q.Parts&music.ArtistAlbumsPart == 0 {
		return music.Result{Value: music.ArtistDetails{Artist: music.Artist{URI: id}}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	s.queries = append(s.queries, struct {
		id    string
		query music.Query
	}{id, q})
	albums := s.albums[id]
	return music.Result{Value: music.ArtistDetails{Albums: music.AlbumPage{ArtistURI: id, Offset: q.Offset, Complete: true, NextOffset: -1, Albums: albums}}, State: music.ReadState{State: music.Ready, Layer: music.Memory, Parts: q.Parts}}, nil
}
func (s *discographyParityService) AuthorizeSavedLibrary(ctx context.Context, _ func(string)) error {
	defer func() { s.stopped <- struct{}{} }()
	select {
	case s.entered <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-s.finish:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func newDiscographyParity(t *testing.T) (*driver, *discographyParityService) {
	t.Helper()
	s := &discographyParityService{
		driverService: driverService{playback: music.Playback{Ready: true}, collections: music.Collections{
			Artists: []music.SavedItem{{ID: externalArtistOne, Name: "First"}, {ID: externalArtistTwo, Name: "Second"}},
			Albums:  []music.SavedItem{{ID: "saved", Name: "Saved moon", ArtistIDs: []string{externalArtistOne}}}, ArtistState: "ready", AlbumState: "ready",
		}},
		albums:  map[string][]music.SavedItem{externalArtistOne: {{ID: "old", Name: "Old"}}, externalArtistTwo: {{ID: "new", Name: "New"}}},
		entered: make(chan struct{}, 1), finish: make(chan error, 1), stopped: make(chan struct{}, 1),
	}
	d := menuSessionDriver(t, s, ui.Options{})
	d.key("tab")
	return d, s
}
func discographyParityPress(d *driver) tea.Cmd {
	d.t.Helper()
	return d.send(keyPress("enter"))
}
func discographyParityMenu(d *driver, index int) tea.Cmd {
	d.t.Helper()
	return selectMenu(d.t, d, index)
}
func discographyParityQueries(t *testing.T, s *discographyParityService, ids []string, policies []music.ReadPolicy) {
	t.Helper()
	if len(s.queries) != len(ids) {
		t.Fatalf("artist queries=%+v, want %v", s.queries, ids)
	}
	for i, q := range s.queries {
		if q.id != ids[i] || q.query.Policy != policies[i] || q.query.Offset != 0 || q.query.Parts != music.Metadata|music.ArtistAlbumsPart {
			t.Fatalf("artist query %d = %+v, want id=%s policy=%v offset=0 metadata+albums", i, q, ids[i], policies[i])
		}
	}
}
func discographyParityNoSideEffects(t *testing.T, s *discographyParityService) {
	t.Helper()
	if s.libraryCalls != 1 || len(s.opens) != 0 || len(s.actions) != 0 || len(s.searches) != 0 {
		t.Fatalf("unwanted provider work: collection reads=%d opens=%v actions=%v searches=%v", s.libraryCalls, s.opens, s.actions, s.searches)
	}
}

func TestArtistDiscographyStaleResponse(t *testing.T) {
	d, s := newDiscographyParity(t)
	stale := discographyParityPress(d)
	if stale == nil {
		t.Fatal("missing initial artist command")
	}
	d.key("esc")
	d.key("j")
	current := discographyParityPress(d)
	if current == nil {
		t.Fatal("missing second artist command")
	}
	old := stale()
	d.send(current())
	d.send(old)
	if strings.Contains(d.view(), "Old") {
		t.Fatalf("stale artist accepted:\n%s", d.view())
	}
	discographyParityQueries(t, s, []string{externalArtistOne, externalArtistTwo}, []music.ReadPolicy{music.PreferLocal, music.PreferLocal})
	// Two refreshes of the same artist have distinct generations. Execute the
	// older provider read first, then deliver it after the newer response.
	stale = discographyParityMenu(d, 2)
	if stale == nil {
		t.Fatal("missing first reload")
	}
	old = stale()
	s.albums[externalArtistTwo] = []music.SavedItem{{ID: "fresh", Name: "Fresh"}}
	// Leave and return to invalidate the pending generation, then refresh again.
	d.key("esc") // dismiss refresh menu
	d.key("backspace")
	d.has("First", "Second")
	d.key("j")
	current = discographyParityPress(d)
	if current == nil {
		t.Fatal("missing newer artist request")
	}
	d.send(current())
	d.send(old)
	d.has("Fresh")
	if strings.Contains(d.view(), "Old") {
		t.Fatalf("stale generation accepted:\n%s", d.view())
	}
	discographyParityNoSideEffects(t, s)
	// An account transition must also invalidate an in-flight artist reply.
	other, accountService := newDiscographyParity(t)
	accountService.playback.Account = "first-account"
	other.pulse()
	pending := discographyParityPress(other)
	if pending == nil {
		t.Fatal("missing account-scoped artist request")
	}
	accountReply := pending()
	accountService.playback.Account = "second-account"
	other.pulse()
	other.send(accountReply)
	if strings.Contains(other.view(), "Old") {
		t.Fatalf("prior account discography accepted:\n%s", other.view())
	}
	discographyParityQueries(t, accountService, []string{externalArtistOne}, []music.ReadPolicy{music.PreferLocal})
	discographyParityNoSideEffects(t, accountService)
}

func TestArtistF5ReloadOnlyDiscography(t *testing.T) {
	d, s := newDiscographyParity(t)
	initial := discographyParityPress(d)
	if initial == nil {
		t.Fatal("missing initial artist load")
	}
	d.send(initial())
	d.has("Old")
	cmd := discographyParityMenu(d, 2)
	if cmd == nil || !strings.Contains(d.view(), "Old") {
		t.Fatal("refresh lost cached discography or command")
	}
	if another := discographyParityMenu(d, 2); another != nil {
		t.Fatal("duplicate reload scheduled while pending")
	}
	d.send(cmd())
	d.has("Old")
	discographyParityQueries(t, s, []string{externalArtistOne, externalArtistOne}, []music.ReadPolicy{music.PreferLocal, music.Revalidate})
	discographyParityNoSideEffects(t, s)
}

func TestArtistAuthorizationConfirmationAndReload(t *testing.T) {
	d, s := newDiscographyParity(t)
	initial := discographyParityPress(d)
	if initial == nil {
		t.Fatal("missing initial artist load")
	}
	d.send(initial())
	discographyParityMenu(d, 1)
	d.has("Enter to authorize")
	select {
	case <-s.entered:
		t.Fatal("authorization began without confirmation")
	default:
	}
	// Denial leaves cached albums and provider queries untouched.
	d.key("esc")
	d.has("Old")
	select {
	case <-s.entered:
		t.Fatal("denial authorized")
	default:
	}
	discographyParityMenu(d, 1)
	d.key("enter")
	select {
	case <-s.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("authorizer not called")
	}
	s.finish <- nil
	var reload tea.Cmd
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		batch := d.model.Init()().(tea.BatchMsg)
		cmd := d.send(batch[2]())
		if strings.Contains(d.view(), "authorized") {
			reload = cmd
			break
		}
	}
	if reload == nil {
		t.Fatalf("authorization did not schedule reload: %s", d.view())
	}
	pending, ok := reload().(tea.BatchMsg)
	if !ok || len(pending) < 2 || pending[1] == nil {
		t.Fatalf("expected artist reload batch, got %T (%d commands)", pending, len(pending))
	}
	d.send(pending[1]())
	d.has("Old")
	discographyParityQueries(t, s, []string{externalArtistOne, externalArtistOne}, []music.ReadPolicy{music.PreferLocal, music.PreferLocal})
	discographyParityNoSideEffects(t, s)
	select {
	case <-s.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("completed authorizer did not stop")
	}
	// A second attempt can be cancelled without scheduling a third read.
	discographyParityMenu(d, 1)
	d.key("enter")
	select {
	case <-s.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("second authorizer not called")
	}
	d.key("esc")
	select {
	case <-s.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not join authorizer")
	}
	d.pulse()
	select {
	case <-s.entered:
		t.Fatal("cancel retried authorization")
	default:
	}
	if len(s.queries) != 2 {
		t.Fatalf("cancel reloaded discography: %+v", s.queries)
	}
	d.has("Old")
}
