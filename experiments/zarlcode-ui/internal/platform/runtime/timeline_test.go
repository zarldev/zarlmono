package runtime_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
)

func TestTimeline(t *testing.T) {
	start := time.Unix(100, 0)
	at := func(n int) time.Time { return start.Add(time.Duration(n) * time.Second) }
	snapshot := runtime.Snapshot{Agents: map[string]runtime.Agent{
		"root":    {ID: "root", StartedAt: start},
		"one":     {ID: "one", ParentID: "root", StartedAt: at(1), FinishedAt: at(6)},
		"two":     {ID: "two", ParentID: "root", StartedAt: at(3)},
		"nested":  {ID: "nested", ParentID: "two", StartedAt: at(4), FinishedAt: at(7)},
		"unknown": {ID: "unknown", ParentID: "missing"},
	}}
	lanes := snapshot.Timeline(at(10))
	if len(lanes) != 5 {
		t.Fatalf("got %d runs", len(lanes))
	}
	for i, want := range []struct {
		id       string
		depth    int
		from, to float64
	}{
		{"root", 0, 0, 1}, {"two", 1, .3, 1}, {"nested", 2, .4, .7}, {"one", 1, .1, .6}, {"unknown", 0, 0, 0},
	} {
		l := lanes[i]
		if l.Agent.ID != want.id || l.Depth != want.depth || l.Start != want.from || l.End != want.to || l.Timed != (want.id != "unknown") {
			t.Fatalf("lane %d = %+v, want %+v", i, l, want)
		}
	}
	if got := snapshot.Timeline(at(20))[3].Agent.Elapsed(at(20)); got != 5*time.Second {
		t.Fatalf("settled run drifted: %s", got)
	}
}
