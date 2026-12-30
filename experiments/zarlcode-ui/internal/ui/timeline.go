package ui

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
)

const timelineEase = 200 * time.Millisecond

type laneBounds struct{ start, end float64 }

type laneMotion struct {
	from, to laneBounds
	started  time.Time
	running  bool
}

func (m laneMotion) bounds(now time.Time) laneBounds {
	if m.started.IsZero() || !now.Before(m.started.Add(timelineEase)) {
		return m.to
	}
	left := 1 - max(0, float64(now.Sub(m.started))/float64(timelineEase))
	weight := left * left
	return laneBounds{
		start: m.to.start + (m.from.start-m.to.start)*weight,
		end:   m.to.end + (m.from.end-m.to.end)*weight,
	}
}

type timelineMotion struct {
	selected  string
	at, until time.Time
	bars      map[string]laneMotion
}

// Refresh targets only when the inspector already reads a new projection.
// Stable run IDs preserve continuity when the list's ordering changes.
func (c *chats) syncTimeline() {
	i, s := &c.inspector, &c.items[c.current]
	d := &i.directory
	now := time.Now()
	d.clock = now
	d.lanes = s.thread.RuntimeSnapshot().Timeline(now)
	previous := d.timeline
	next := timelineMotion{selected: s.agentID, at: now}
	if i.ui.ReducedMotion {
		d.timeline = next
		return
	}
	if i.cache.session != c.current || i.cache.tab != InspectorTabs.AGENTS || previous.selected != s.agentID {
		previous = timelineMotion{}
	}
	for _, lane := range d.lanes {
		if !lane.Timed {
			continue
		}
		a := lane.Agent
		running := s.thread.Busy() && runState(a) == ActivityStates.RUNNING
		target := laneBounds{start: lane.Start, end: lane.End}
		bar := laneMotion{to: target, running: running}
		if old, ok := previous.bars[a.ID]; ok {
			if old.to == target && !old.started.IsZero() && now.Before(old.started.Add(timelineEase)) {
				bar.from, bar.started = old.from, old.started
			} else if old.to != target && (old.running || running) {
				// Continue from the displayed interval, never overshoot either observation.
				if from := old.bounds(previous.at); from != target {
					bar.from, bar.started = from, now
				}
			}
		}
		if !bar.started.IsZero() {
			end := bar.started.Add(timelineEase)
			if end.After(next.until) {
				next.until = end
			}
		}
		if running || !bar.started.IsZero() {
			if next.bars == nil {
				next.bars = make(map[string]laneMotion)
			}
			next.bars[a.ID] = bar
		}
	}
	d.timeline = next
	if next.until.After(previous.until) {
		c.startCue()
	}
}

func (c *chats) tickTimeline(now time.Time) bool {
	i := &c.inspector
	t := &i.directory.timeline
	if !i.visible.Get() || c.items[c.current].tab != InspectorTabs.AGENTS || i.ui.ReducedMotion {
		redraw := !t.until.IsZero()
		*t = timelineMotion{}
		return redraw
	}
	if t.until.IsZero() {
		return false
	}
	t.at = now
	if !now.Before(t.until) {
		t.until = time.Time{}
	}
	return true
}

func runState(a platformruntime.Agent) ActivityState {
	if a.RecordOrder != 0 {
		switch a.Status {
		case "recorded · completed":
			return ActivityStates.DONE
		case "recorded · failed":
			return ActivityStates.FAILED
		default:
			return ActivityStates.UNKNOWN
		}
	}
	switch runner.TerminalReason(a.Status) {
	case runner.TerminalCompleted:
		return ActivityStates.DONE
	case runner.TerminalError, runner.TerminalMaxIterations:
		return ActivityStates.FAILED
	case runner.TerminalCancelled:
		return ActivityStates.UNKNOWN
	}
	if a.FinishedAt.IsZero() && !a.StartedAt.IsZero() {
		return ActivityStates.RUNNING
	}
	return ActivityStates.UNKNOWN
}

func laneDescription(lane platformruntime.Lane, now time.Time) string {
	a := lane.Agent
	name := laneName(a)
	if lane.Depth > 0 {
		name = strings.Repeat("  ", min(lane.Depth-1, 5)) + "↳ " + name
	}
	label := name + "  ·  " + runStatus(a)
	if duration := runDuration(a, now); duration != "" {
		label += "  ·  " + duration
	}
	if lane.Timed {
		label += fmt.Sprintf("  ·  start +%s", lane.Offset.Round(time.Millisecond))
	}
	if target := laneTarget(a); target != "" {
		label += "  ·  " + target
	}
	return label
}

func laneTarget(a platformruntime.Agent) string {
	if a.Provider == "" || a.Model == "" {
		return cmp.Or(a.Model, a.Provider)
	}
	return a.Provider + " / " + a.Model
}

func laneName(a platformruntime.Agent) string {
	purpose, _, _ := strings.Cut(strings.TrimSpace(a.Purpose), "\n")
	return cmp.Or(a.Name, ansi.Truncate(purpose, 72, "…"), agentName(a))
}

// Paint the branch and shared clock on the same selectable row. The accessible
// label includes the start offset and duration independently of the graphics.
func (d *directory) paintLane(r *f.Renderer, index int, b f.Rect, reducedMotion bool) {
	lane := d.lanes[index]
	a := lane.Agent
	visual := visualStatus(runState(a))
	axis := b
	axis.W = min(200, b.W*0.31)
	axis.X = b.X + b.W - axis.W
	axis.Y += b.H/2 - 3
	axis.H = 6
	if lane.Timed {
		r.Fill(axis, 3, guide)
		bounds := laneBounds{start: lane.Start, end: lane.End}
		if motion, ok := d.timeline.bars[a.ID]; ok && !reducedMotion {
			bounds = motion.bounds(d.timeline.at)
		}
		bar := axis
		bar.W = min(axis.W, max(3, (bounds.end-bounds.start)*axis.W))
		bar.X += min(axis.W-bar.W, bounds.start*axis.W)
		r.Fill(bar, 3, visual.Color)
		b.W -= axis.W + spaceSM
	}
	meta := a.Status
	if meta == "" {
		meta = runStatus(a)
	}
	if duration := runDuration(a, d.clock); duration != "" {
		meta += " · " + duration
	}
	width, _ := r.Measure(meta, 12, 500)
	width = min(width, b.W*0.6)
	metaBox := b
	metaBox.X += b.W - width
	metaBox.W = width
	r.Text(metaBox, meta, 12, 500, visual.Color, false)
	b.W -= width + spaceSM
	indent := float64(min(5, lane.Depth)) * 9
	if lane.Depth > 0 {
		r.Fill(f.Rect{X: b.X + indent - 5, Y: b.Y, W: 1, H: b.H / 2}, 0, guide)
		r.Fill(f.Rect{X: b.X + indent - 5, Y: b.Y + b.H/2, W: 5, H: 1}, 0, guide)
	}
	b.X += indent
	b.W = max(0, b.W-indent)
	// Prioritise the task on small panes. Wider lanes expose the route in
	// place; the full provider and model remain available in the detail view.
	if target := laneTarget(a); target != "" && b.W >= 155 {
		box := b
		box.W = min(210, b.W*.46)
		box.X += b.W - box.W
		tag, _ := fitToolText(target, box.W, rendererTextWidth(r, metaSize, 400))
		if tag != target && a.Model != "" {
			tag, _ = fitToolText(a.Model, box.W, rendererTextWidth(r, metaSize, 400))
		}
		r.Text(box, tag, metaSize, 400, muted, false)
		b.W -= box.W + spaceSM
	}
	title, _ := fitToolText(visual.Glyph+" "+laneName(a), b.W, rendererTextWidth(r, controlSize, 550))
	r.Text(b, title, controlSize, 550, ink, false)
}

func (c *chats) agentKey(index int, key f.Key, mods f.Modifiers) bool {
	d := &c.inspector.directory
	if c.items[c.current].tab != InspectorTabs.AGENTS || index < 0 || index >= len(d.lanes) || mods.Control || mods.Meta || mods.Alt || mods.Shift {
		return false
	}
	a := d.lanes[index].Agent
	switch key {
	case f.KeyLeft:
		return c.focusRun(a.ParentID)
	case f.KeyRight:
		for _, l := range d.lanes {
			if l.Agent.ParentID == a.ID {
				return c.focusRun(l.Agent.ID)
			}
		}
	}
	return false
}

func (c *chats) focusRun(id string) bool {
	if id == "" {
		return false
	}
	d := &c.inspector.directory
	for index, lane := range d.lanes {
		if lane.Agent.ID == id {
			c.chooseDirectory(index)
			d.list.Select(index)
			d.list.Reveal(index)
			c.inspector.ui.FocusWidget("inspector-items")
			return true
		}
	}
	return false
}
