package ui_test

import (
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// waitForNavigationView advances public timer updates while the preview loader
// resolves the selected album; no private model state or timer goroutine is used.
func waitForNavigationView(t *testing.T, d *driver, marker string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		d.pulse()
		if strings.Contains(d.view(), marker) {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("view never showed %q after provider load:\n%s", marker, d.view())
}

// navigationSessionService serializes the fixture's request bookkeeping now
// that the real session's preview worker can issue requests concurrently.
type navigationSessionService struct {
	*driverService
	mu sync.Mutex
}

func (s *navigationSessionService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.driverService.Get(ctx, kind, id, q)
}

func newNavigationSessionDriver(t *testing.T, service *driverService, options ui.Options) *driver {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	options.DataDir = t.TempDir()
	session, err := ui.NewSession(t.Context(), &navigationSessionService{driverService: service}, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	d := &driver{t: t, model: session, service: service}
	batch, ok := session.Init()().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("missing startup library command")
	}
	d.send(batch[0]())
	return d
}
