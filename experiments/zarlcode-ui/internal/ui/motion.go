package ui

import (
	"image/color"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// Cues decorate already-applied state. The window owns the clock and stops
// requesting frames after the last fade, even when a pane has been hidden.
const (
	cueDuration = 350 * time.Millisecond
	// FluidUI's frame clock is in seconds. Keep the leading edge brisk and
	// let the wash behind it linger without delaying the next command.
	waveTravel = 0.48
	waveFade   = 1.15
	waveLength = waveTravel + waveFade
)

type feedback struct {
	until, copyUntil              time.Time
	model, plan, promoted, pinned time.Time
	pending                       []int
	toolWaves                     map[int]float64
	queueUntil                    float64
}

func (c *chats) startCue() time.Time {
	if c.inspector.ui.ReducedMotion {
		return time.Time{}
	}
	now := time.Now()
	c.cues.until = now.Add(cueDuration)
	return now
}

func cueStrength(started, now time.Time) float64 {
	if started.IsZero() || now.Before(started) {
		return 0
	}
	left := max(0, 1-float64(now.Sub(started))/float64(cueDuration))
	return left * left
}

func motionTint(base, tint color.NRGBA, started, now time.Time) color.NRGBA {
	amount := 0.17 * cueStrength(started, now)
	mix := func(a, b uint8) uint8 {
		return uint8(float64(a) + (float64(b)-float64(a))*amount + 0.5)
	}
	return color.NRGBA{R: mix(base.R, tint.R), G: mix(base.G, tint.G), B: mix(base.B, tint.B), A: base.A}
}

// A single frame may drain several starts and finishes. Track only those new
// handles and unfinished calls, never walk or replay the transcript on redraw.
func (c *chats) trackCompletions(before int) {
	t := &c.items[c.current].thread
	q := &c.cues
	for id := before + 1; id <= t.CallCount(); id++ {
		q.pending = append(q.pending, id)
	}
	open := q.pending[:0]
	for _, id := range q.pending {
		call := t.Tool(id)
		if !call.Done {
			open = append(open, id)
			continue
		}
		if c.inspector.ui.ReducedMotion || call.IsControl() || call.IsPlan() || call.Process != "" {
			continue
		}
		if q.toolWaves == nil {
			q.toolWaves = make(map[int]float64)
		}
		q.toolWaves[id] = c.inspector.ui.AnimationTime + waveLength
	}
	q.pending = open
}

// Paint under the text. The soft front leaves a uniform tint behind it, so
// the whole row returns to its ordinary surface at the same time.
func paintWave(r *f.Renderer, b f.Rect, tint color.NRGBA, remaining float64) {
	if remaining <= 0 || b.W <= 0 || b.H <= 0 {
		return
	}
	// Muted text colours otherwise wash out to grey over the row. Increase
	// saturation for the translucent layer only, keeping the theme's hue.
	peak := float64(max(tint.R, tint.G, tint.B))
	spread := peak - float64(min(tint.R, tint.G, tint.B))
	gain := min(3, peak/max(1, spread))
	deepen := func(v uint8) uint8 { return uint8(max(0, peak-gain*(peak-float64(v)))) }
	tint.R, tint.G, tint.B = deepen(tint.R), deepen(tint.G), deepen(tint.B)
	if remaining <= waveFade {
		fade := remaining / waveFade
		tint.A = uint8(0.19 * float64(tint.A) * fade * fade)
		r.Fill(b, 0, tint)
		return
	}
	front := 1.5*(waveLength-remaining)/waveTravel - 0.16
	stop := func(x, opacity float64) f.ColorStop {
		shade := tint
		shade.A = uint8(opacity * float64(tint.A))
		return f.Stop(max(0, min(1, x)), shade)
	}
	_ = r.FillGradient(b, 0, f.Gradient{Kind: f.LinearGradient, X1: 1, Stops: []f.ColorStop{
		stop(0, .19), stop(front-.34, .19), stop(front-.12, .28),
		stop(front, .32), stop(front+.16, 0), stop(1, 0),
	}})
}

// Underline only the control whose value just changed, without relayout or
// replacing its focus ring. Colours come from the active startup palette.
func (c *chats) bindCues(u *f.UI) {
	underline := func(id string, started *time.Time, tint color.NRGBA) {
		w, _ := u.Lookup(id)
		w.PaintControl = func(r *f.Renderer, widget *f.Widget, _ f.ControlState) bool {
			if !started.IsZero() && !u.ReducedMotion {
				if amount := cueStrength(*started, time.Now()); amount > 0 {
					b := widget.Bounds
					shade := tint
					shade.A = uint8(float64(tint.A) * amount)
					r.Fill(f.Rect{X: b.X, Y: b.Y + b.H - 2, W: min(96, b.W), H: 2}, 1, shade)
				}
			}
			return false // keep the native label, disabled state and focus treatment
		}
	}
	underline("active-model", &c.cues.model, sage)
	underline("step-count", &c.cues.plan, sage)
	queue, _ := u.Lookup("queue-count")
	queue.PaintControl = func(r *f.Renderer, w *f.Widget, _ f.ControlState) bool {
		if !u.ReducedMotion {
			paintWave(r, w.Bounds, amber, c.cues.queueUntil-u.AnimationTime)
		}
		return false
	}
	underline("state", &c.cues.promoted, steel)
	underline("inspect-heading", &c.cues.pinned, steel)
}

func (c *chats) tickFeedback(now time.Time) bool {
	u := c.inspector.ui
	redraw := !c.cues.until.IsZero() || c.cues.queueUntil > 0 || len(c.cues.toolWaves) > 0
	if u.ReducedMotion || !c.tray.visible.Get() || u.AnimationTime >= c.cues.queueUntil {
		c.cues.queueUntil = 0
	}
	for id, until := range c.cues.toolWaves {
		if u.ReducedMotion || u.AnimationTime >= until {
			delete(c.cues.toolWaves, id)
		}
	}
	if redraw && (!now.Before(c.cues.until) || c.inspector.ui.ReducedMotion) {
		c.cues.until = time.Time{}
	}
	if !c.cues.copyUntil.IsZero() && (!now.Before(c.cues.copyUntil) || !c.mark.available.Get()) {
		c.resetCopy()
		redraw = true
	}
	return redraw
}

func (c *chats) resetCopy() {
	w, _ := c.inspector.ui.Lookup("copy-selection")
	w.Icons.Leading = lucide.Copy
	c.cues.copyUntil = time.Time{}
}
