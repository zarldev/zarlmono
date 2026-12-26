package screen

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/jezek/xgb/xproto"

	"github.com/zarldev/zarlmono/zkit/agent/computer/render"
)

var (
	// ErrStaleFrame rejects a foreign, expired, altered or already acted-on sample.
	ErrStaleFrame = errors.New("stale screen frame")
	// ErrFocusChanged reports that the captured window no longer owns focus.
	ErrFocusChanged = errors.New("window does not own keyboard focus")
	// ErrGeometryChanged reports that the captured geometry no longer matches.
	ErrGeometryChanged = errors.New("window geometry changed")
	// ErrKeycode rejects keycodes outside the X server's supported range.
	ErrKeycode = errors.New("unsupported X11 keycode")
)

// Receipt correlates an input pair with a capture. AcknowledgedAt records
// server acceptance, not application handling. A nonzero SubmittedAt on error
// indicates an uncertain outcome; do not retry against the same capture.
type Receipt struct {
	Source         render.SourceID
	Sequence       uint64
	SubmittedAt    time.Time
	AcknowledgedAt time.Time
}

// Click sends a synthetic primary press and release to this window at a
// frame-local position. It does not warp the pointer or target another client.
// Applications ignoring synthetic SendEvent input require a different adapter.
func (w *Window) Click(ctx context.Context, sample render.Capture[Frame], point image.Point, maxAge time.Duration) (Receipt, error) {
	if !point.In(sample.Value.Bounds()) {
		return Receipt{}, ErrRegion
	}
	p := point.Add(sample.Value.Origin())
	if p.X < 0 || p.X > math.MaxInt16 || p.Y < 0 || p.Y > math.MaxInt16 {
		return Receipt{}, ErrRegion
	}
	root := sample.Value.geometry.origin.Add(p)
	if root.X < math.MinInt16 || root.X > math.MaxInt16 || root.Y < math.MinInt16 || root.Y > math.MaxInt16 {
		return Receipt{}, ErrRegion
	}
	press := xproto.ButtonPressEvent{
		Detail: 1, Root: sample.Value.geometry.root, Event: w.id, SameScreen: true,
		EventX: int16(p.X), EventY: int16(p.Y),
		RootX: int16(root.X), RootY: int16(root.Y),
	}
	release := xproto.ButtonReleaseEvent(press)
	release.State = xproto.ButtonMask1
	return w.send(ctx, sample, maxAge, eventPair{
		down: press.Bytes(), up: release.Bytes(), downMask: xproto.EventMaskButtonPress, upMask: xproto.EventMaskButtonRelease,
	})
}

// PressKey sends a synthetic key press and release, using the selected
// display's native keycode rather than assuming a keyboard layout.
func (w *Window) PressKey(ctx context.Context, sample render.Capture[Frame], code xproto.Keycode, maxAge time.Duration) (Receipt, error) {
	if code < w.minKey || code > w.maxKey {
		return Receipt{}, ErrKeycode
	}
	origin := sample.Value.geometry.origin
	if origin.X < math.MinInt16 || origin.X > math.MaxInt16 || origin.Y < math.MinInt16 || origin.Y > math.MaxInt16 {
		return Receipt{}, ErrRegion
	}
	press := xproto.KeyPressEvent{
		Detail: code, Root: sample.Value.geometry.root, Event: w.id, SameScreen: true,
		RootX: int16(origin.X), RootY: int16(origin.Y),
	}
	return w.send(ctx, sample, maxAge, eventPair{
		down: press.Bytes(), up: xproto.KeyReleaseEvent(press).Bytes(), downMask: xproto.EventMaskKeyPress, upMask: xproto.EventMaskKeyRelease,
	})
}

type eventPair struct {
	down, up         []byte
	downMask, upMask uint32
}

func (w *Window) checkInput(ctx context.Context, s render.Capture[Frame], maxAge time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	basis := s.Value.stamp
	if basis.source != w.source || basis.sequence <= w.acted || basis != (stamp{source: s.Source, sequence: s.Sequence, at: s.CapturedAt}) || time.Since(basis.at) >= maxAge {
		return ErrStaleFrame
	}
	g, err := w.geometry()
	if err != nil {
		return err
	}
	if g != s.Value.geometry {
		return ErrGeometryChanged
	}
	focus, err := xproto.GetInputFocus(w.conn).Reply()
	if err != nil {
		return fmt.Errorf("query window focus: %w", err)
	}
	if focus.Focus != w.id {
		return ErrFocusChanged
	}
	return ctx.Err()
}

func (w *Window) send(ctx context.Context, sample render.Capture[Frame], maxAge time.Duration, events eventPair) (Receipt, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.checkInput(ctx, sample, maxAge); err != nil {
		return Receipt{}, err
	}
	now := time.Now()
	if now.Sub(sample.CapturedAt) >= maxAge {
		return Receipt{}, ErrStaleFrame
	}
	// All frames acquired before this input are now pre-action state, even
	// those captured while a slower policy was processing the chosen frame.
	w.acted = w.sequence
	receipt := Receipt{Source: w.source, Sequence: sample.Sequence, SubmittedAt: now}
	// Queue both before awaiting either acknowledgment. Once started, a
	// cancellation must not leave a press without its matching release.
	down := xproto.SendEventChecked(w.conn, false, w.id, events.downMask, string(events.down))
	up := xproto.SendEventChecked(w.conn, false, w.id, events.upMask, string(events.up))
	if err := errors.Join(down.Check(), up.Check()); err != nil {
		return receipt, fmt.Errorf("send window input pair: %w", err)
	}
	receipt.AcknowledgedAt = time.Now()
	return receipt, nil
}
