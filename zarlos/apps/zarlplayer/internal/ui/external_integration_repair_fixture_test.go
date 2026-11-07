package ui_test

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// integrationRepairDriver owns a session and observes its initial playback through
// the same timer update used by the interactive program.
func integrationRepairDriver(t *testing.T, service music.Service, demo ...bool) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	options := ui.Options{DataDir: t.TempDir()}
	if len(demo) > 0 {
		options.Demo = demo[0]
	}
	session, err := ui.NewSession(t.Context(), service, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	session.AttachGraphics(&bytes.Buffer{})
	d := &driver{t: t, model: session}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) < 3 {
		t.Fatal("missing startup load or timer")
	}
	d.send(batch[0]())
	d.resize(90, 25)
	d.pulse()
	return d
}

func integrationRepairSpecialKey(d *driver, code rune) {
	d.t.Helper()
	d.run(d.send(tea.KeyPressMsg{Code: code}))
}

type integrationRepairLyricsService struct {
	driverService
	updated chan struct{}
	reads   atomic.Int32
}

func (s *integrationRepairLyricsService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.TRACK && q.Parts&music.LyricsPart != 0 {
		if s.reads.Add(1) == 1 {
			return music.Result{Value: music.TrackDetails{Track: music.Track{URI: id}, Lyrics: music.LyricsComponent{State: music.Pending}}, State: music.ReadState{State: music.Pending, Parts: q.Parts}, Updated: s.updated}, nil
		}
		return music.Result{Value: music.TrackDetails{Track: music.Track{URI: id}, Lyrics: music.LyricsComponent{State: music.Unavailable}}, State: music.ReadState{State: music.Ready, Parts: q.Parts}}, nil
	}
	return s.driverService.Get(ctx, kind, id, q)
}

func integrationRepairWait(t *testing.T, d *driver, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		if strings.Contains(d.view(), want) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("view missing %q: %s", want, d.view())
}
