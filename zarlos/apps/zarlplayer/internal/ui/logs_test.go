package ui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type logsFixture struct {
	driverService
	calls   []music.Kind
	details music.LogDetails
	fail    bool
}

func (f *logsFixture) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	f.calls = append(f.calls, kind)
	if kind == music.LOGS {
		if id != "runtime" || q.Policy != music.LocalOnly || q.Parts != music.Metadata || f.fail {
			return music.Result{}, music.ErrUnsupported
		}
		return music.Result{Value: f.details}, nil
	}
	return f.driverService.Get(ctx, kind, id, q)
}
func logsReads(f *logsFixture) int {
	n := 0
	for _, kind := range f.calls {
		if kind == music.LOGS {
			n++
		}
	}
	return n
}
func TestLogsIndependentFullscreen(t *testing.T) {
	f := &logsFixture{details: music.LogDetails{Entries: []music.LogEntry{{Sequence: 1, Time: time.Date(2025, 1, 1, 12, 13, 14, 0, time.UTC), Level: "warning", Component: "audio", Operation: "retry", Message: "controlled"}}, Dropped: 2}}
	d := remainingPagesDriver(t, f)
	d.key("d")
	d.has("logs", "controlled", "dropped 2")
	before := logsReads(f)
	for _, key := range []string{"y", "B", "a", "space", "j"} {
		if key == "space" {
			integrationRepairSpecialKey(d, uv.KeySpace)
		} else {
			d.key(key)
		}
	}
	if len(f.actions) != 0 {
		t.Fatalf("logs dispatched underlying actions: %+v", f.actions)
	}
	d.key("esc")
	if strings.Contains(d.view(), "controlled") {
		t.Fatal("logs did not close")
	}
	if logsReads(f) != before {
		t.Fatalf("unexpected logs reads: %v", f.calls)
	}
}
func TestLogsPollFollowAnchorAndUnavailable(t *testing.T) {
	f := &logsFixture{details: music.LogDetails{Entries: []music.LogEntry{{Sequence: 1, Message: "one"}, {Sequence: 2, Message: "two"}, {Sequence: 3, Message: "three"}, {Sequence: 4, Message: "four"}}}}
	d := remainingPagesDriver(t, f)
	d.resize(80, 6)
	d.key("d")
	d.has("three", "four", "live")
	integrationRepairSpecialKey(d, uv.KeyUp)
	d.has("paused", "two", "three")
	integrationRepairSpecialKey(d, uv.KeyHome)
	d.has("one", "paused")
	integrationRepairSpecialKey(d, uv.KeyEnd)
	d.has("four", "live")
	d.key("d")
	f.fail = true
	d.key("d")
	d.has("logs unavailable")
}
func TestLogsViewPureAndCanceledLoadingIntents(t *testing.T) {
	f := &logsFixture{details: music.LogDetails{Entries: []music.LogEntry{{Sequence: 1, Message: "first"}, {Sequence: 2, Message: "second"}, {Sequence: 3, Message: "third"}, {Sequence: 4, Message: "fourth"}}}}
	d := remainingPagesDriver(t, f)
	d.resize(80, 6)
	d.key("d")
	integrationRepairSpecialKey(d, uv.KeyHome)
	before := d.view()
	if next := d.view(); next != before {
		t.Fatalf("View mutated paused viewport: %q / %q", before, next)
	}
	integrationRepairSpecialKey(d, uv.KeyEnd)
	before = d.view()
	if next := d.view(); next != before {
		t.Fatalf("View mutated following viewport: %q / %q", before, next)
	}
	d.key("d")
	if strings.Contains(d.view(), "fourth") {
		t.Fatal("closed logs still rendered")
	}
	d.key("d")
	d.has("fourth")
}

func TestDemoLyricsClosedPendingFlightReachesUnavailable(t *testing.T) {
	updated := make(chan struct{})
	service := &integrationRepairLyricsService{driverService: driverService{playback: music.Playback{Ready: true, Account: "demo", Track: music.Track{URI: "spotify:track:a"}}}, updated: updated}
	d := integrationRepairDriver(t, service, true)
	d.key("y")
	integrationRepairWait(t, d, "loading lyrics")
	d.key("d")
	d.has("logs")
	close(updated)
	d.key("d")
	integrationRepairWait(t, d, "no lyrics available")
	if got := service.reads.Load(); got < 1 {
		t.Fatalf("pending lyrics resource was never read: %d", got)
	}
	if cmd := d.model.Init(); cmd == nil {
		t.Fatal("session timer lost")
	} else if _, ok := cmd().(tea.BatchMsg); !ok {
		t.Fatal("session startup commands missing")
	}
}
