package ui_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func menuSessionDriver(t *testing.T, service music.Service, options ui.Options) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	options.DataDir = t.TempDir()
	session, err := ui.NewSession(t.Context(), service, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	session.AttachGraphics(&bytes.Buffer{})
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing initial library load")
	}
	d.send(batch[0]())
	d.resize(90, 35)
	if service.Snapshot().Ready {
		d.pulse()
	}
	return d
}

func keyPress(name string) tea.KeyPressMsg {
	switch name {
	case "enter":
		return tea.KeyPressMsg{Code: uv.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: uv.KeyEsc}
	case "down":
		return tea.KeyPressMsg{Code: uv.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: uv.KeyUp}
	}
	return tea.KeyPressMsg{Text: name}
}

func selectMenu(t *testing.T, d *driver, index int) tea.Cmd {
	t.Helper()
	d.send(keyPress("m"))
	d.send(keyPress("home"))
	for range index {
		d.send(keyPress("j"))
	}
	if !strings.Contains(d.view(), "settings / actions") {
		t.Fatalf("menu not visible: %s", d.view())
	}
	return d.send(keyPress("enter"))
}

type menuStatusService struct {
	driverService
	status music.RequestStatus
}

func (s *menuStatusService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	result, err := s.driverService.Get(ctx, kind, id, q)
	if kind == music.COLLECTION {
		result.State.RefreshProblem = &music.Problem{HTTPStatus: s.status.HTTPStatus, Status: "HTTP 429"}
	}
	return result, err
}

type callbackService struct {
	driverService
	entered chan struct{}
	finish  chan error
	url     string
}

func (s *callbackService) AuthorizeSavedLibrary(ctx context.Context, showURL func(string)) error {
	select {
	case s.entered <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	showURL(s.url)
	select {
	case err := <-s.finish:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func waitAuthView(t *testing.T, d *driver, text string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(d.view(), text) {
			return
		}
		d.pulse()
	}
	t.Fatalf("authorization view never showed %q: %s", text, d.view())
}
