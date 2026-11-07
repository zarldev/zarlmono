package ui_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// The callback provider exposes only its public contract. Session.Close joins its worker.
type authorizationUIService struct {
	callbackService
	stopped chan struct{}
	loads   int
}

func (s *authorizationUIService) AuthorizeSavedLibrary(ctx context.Context, showURL func(string)) error {
	defer close(s.stopped)
	return s.callbackService.AuthorizeSavedLibrary(ctx, showURL)
}

func (s *authorizationUIService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION {
		s.loads++
	}
	return s.callbackService.driverService.Get(ctx, kind, id, q)
}

func authorizationFixture() *authorizationUIService {
	return &authorizationUIService{
		callbackService: callbackService{
			driverService: driverService{playback: music.Playback{Ready: true}, library: []music.Playlist{{ID: "prior", Name: "Prior collection"}}},
			entered:       make(chan struct{}, 1), finish: make(chan error, 1),
			url: "https://accounts.spotify.com/authorize?scope=user-library-read+user-follow-read&redirect_uri=" + url.QueryEscape("http://127.0.0.1:8989/library/oauth/callback") + "&code_challenge=" + strings.Repeat("a", 80),
		},
		stopped: make(chan struct{}),
	}
}

func awaitAuthorizationStart(t *testing.T, s *authorizationUIService) {
	t.Helper()
	select {
	case <-s.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("authorizer not called")
	}
}

func TestLibraryAuthorizationOptInAndSuccess(t *testing.T) {
	s := authorizationFixture()
	d := menuSessionDriver(t, s, ui.Options{})
	selectMenu(t, d, 1)
	d.has("spotify library authorization", "read-only scopes:", "Enter to authorize", "Esc cancel")
	select {
	case <-s.entered:
		t.Fatal("menu selection started authorization before confirmation")
	default:
	}
	d.key("esc")
	d.has("settings / actions")
	select {
	case <-s.entered:
		t.Fatal("confirmation cancel started authorization")
	default:
	}
	selectMenu(t, d, 1)
	d.key("enter")
	d.has("preparing authorization URL…")
	awaitAuthorizationStart(t, s)
	waitAuthView(t, d, "callback: http://127.0.0.1:8989/library/oauth/callback")
	d.has("spotify library authorization", "read-only scopes:", "user-library-read", "user-follow-read", "callback: http://127.0.0.1:8989/library/oauth/callback", "Esc cancel")
	wrapped := strings.Split(ansi.Wrap(s.url, 86, ""), "\n")
	if len(wrapped) < 2 || !strings.Contains(d.view(), wrapped[0]) || !strings.Contains(d.view(), wrapped[1]) {
		t.Fatal("full URL is not rendered across lines")
	}
	s.finish <- nil
	var reload tea.Cmd
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		batch := d.model.Init()().(tea.BatchMsg)
		cmd := d.send(batch[2]())
		if strings.Contains(d.view(), "library authorized; loading saved library…") {
			pending, ok := cmd().(tea.BatchMsg)
			if !ok || len(pending) < 2 {
				t.Fatal("saved library reload was not scheduled")
			}
			for _, action := range pending[1:] {
				if action != nil {
					d.send(action())
				}
			}
			reload = cmd
			break
		}
	}
	if reload == nil {
		t.Fatal("authorization did not schedule a saved library reload")
	}
	d.has("settings / actions", "Prior collection")
	if s.loads < 2 {
		t.Fatalf("saved library reload not executed: %d loads", s.loads)
	}
	select {
	case <-s.stopped:
	default:
		t.Fatal("completed authorization worker did not stop")
	}
}

func TestLibraryAuthorizationFailureCancelAndUnavailable(t *testing.T) {
	s := authorizationFixture()
	d := menuSessionDriver(t, s, ui.Options{})
	selectMenu(t, d, 1)
	d.key("enter")
	awaitAuthorizationStart(t, s)
	s.finish <- errors.New("secret-token-do-not-display")
	waitAuthView(t, d, "library authorization failed")
	d.has("Prior collection", "settings / actions")
	if !s.playback.Ready || strings.Contains(d.view(), "secret-token") {
		t.Fatal("failure changed playback/data or exposed error")
	}
	select {
	case <-s.entered:
		t.Fatal("failure retried authorization")
	default:
	}

	cancelService := authorizationFixture()
	cancelDriver := menuSessionDriver(t, cancelService, ui.Options{})
	selectMenu(t, cancelDriver, 1)
	cancelDriver.key("enter")
	awaitAuthorizationStart(t, cancelService)
	waitAuthView(t, cancelDriver, "copy URL into browser manually")
	cancelDriver.key("esc")
	cancelDriver.has("settings / actions")
	select {
	case <-cancelService.stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not stop worker")
	}
	cancelDriver.pulse()
	if strings.Contains(cancelDriver.view(), cancelService.url) {
		t.Fatal("cancel retained authorization URL")
	}
	select {
	case <-cancelService.entered:
		t.Fatal("cancel retried authorization")
	default:
	}

	cases := []struct {
		name, reason string
		service      music.Service
		options      ui.Options
	}{
		{"unsupported", "service does not support saved library authorization", &driverService{playback: music.Playback{Ready: true}}, ui.Options{}},
		{"disconnected", "connect playback first", &callbackService{driverService: driverService{}}, ui.Options{}},
		{"demo", "unavailable in demo mode", &callbackService{driverService: driverService{playback: music.Playback{Ready: true}}}, ui.Options{Demo: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := menuSessionDriver(t, tc.service, tc.options)
			d.key("m")
			d.key("j")
			d.has("Authorize saved library", tc.reason)
			d.key("enter")
			if strings.Contains(d.view(), "Enter to authorize") {
				t.Fatal("disabled action opened confirmation")
			}
		})
	}
}

var _ tea.Model = (*ui.Session)(nil)
