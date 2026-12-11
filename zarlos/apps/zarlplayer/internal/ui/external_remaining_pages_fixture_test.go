package ui_test

import (
	"bytes"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// remainingPagesDriver owns the session and provides a synchronous startup load.
func remainingPagesDriver(t *testing.T, service music.Service) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	session, err := ui.NewSession(t.Context(), service, ui.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	session.AttachGraphics(&bytes.Buffer{})
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing startup collection load")
	}
	d.send(batch[0]())
	d.resize(90, 25)
	d.pulse()
	return d
}
