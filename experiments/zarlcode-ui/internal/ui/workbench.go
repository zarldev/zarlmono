// Package ui hosts the desktop replay workbench.
package ui

import (
	"fmt"
	"os"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/replay"
)

// NewView builds one local replay window. The host drives updates on the UI
// thread and owns the returned UI until shutdown.
func NewView(history, calls int, play bool, fontPath string, now func() time.Time) (*window.View, error) {
	player, err := replay.New(history, calls)
	if err != nil {
		return nil, err
	}
	var font []byte
	if fontPath != "" {
		font, err = os.ReadFile(fontPath)
		if err != nil {
			return nil, fmt.Errorf("load mono font: %w", err)
		}
	}
	w := &workbench{player: player, history: history, playing: play, following: true, selected: -1,
		state: f.NewProperty(""), totals: f.NewProperty(""), toggle: f.NewProperty("play"),
		jump: f.NewProperty("live"), heading: f.NewProperty(""), details: f.NewProperty(""),
		panel: f.NewProperty(true), main: f.NewProperty(true), hasDiff: f.NewProperty(false), hasFailure: f.NewProperty(false),
		groupLabel: f.NewProperty("collapse"), paneLabel: f.NewProperty("hide inspector"),
		empty: f.NewProperty(history == 0),
	}
	w.status()
	w.inspect()
	v := &window.View{UI: f.NewUI()}
	if err := v.UI.AddTree(w.layout().Width(f.Percent(100)).Height(f.Percent(100))); err != nil {
		v.UI.Close()
		return nil, fmt.Errorf("mount workbench: %w", err)
	}
	v.Theme = carbonCopy()
	if len(font) > 0 {
		v.MonoFontData = font
	}
	v.Update = func() bool { return w.update(now()) }
	v.NextUpdate = func() time.Duration {
		if !w.playing {
			return -1
		}
		return max(0, w.next.Sub(now()))
	}
	v.UI.OnKey = func(k f.Key, _ f.Modifiers) bool {
		if k == f.KeyEscape && w.playing {
			w.stop()
			return true
		}
		return false
	}
	v.Layout = func(width, height int) error {
		if narrow := width < 970; narrow != w.narrow {
			w.narrow = narrow
			w.setInspector(!narrow && !w.inspectorHidden)
		}
		return nil
	}
	return v, nil
}

// All callbacks run on the FluidUI view thread. Each tick has a bounded event
// budget and requests a single paint, independent of archived row count.
type workbench struct {
	player                                                               *replay.Player
	list                                                                 *f.VirtualList
	history, selected, pinnedCount                                       int
	playing, following, stopped, collapsed, showDiff, narrow             bool
	inspectorHidden                                                      bool // Wide layout preference, independent of narrow detail navigation.
	next                                                                 time.Time
	state, totals, toggle, jump, heading, details, groupLabel, paneLabel *f.Property[string]
	panel, main, hasDiff, hasFailure, empty                              *f.Property[bool]
}

func (w *workbench) layout() f.Element {
	header := f.FlexRow(
		f.Text("zarlcode").Weight(700).FontSize(20).Color(ink),
		label("/  zarlmono", steel), space(), label("REPLAY", mauve), label("", ink).BindText(w.state),
		f.Button("play").ID("toggle").BindText(w.toggle).OnClick(w.togglePlayback),
		f.Button("stop").Variant(f.Outline).OnClick(w.stop),
		f.Button("reset").Variant(f.Ghost).OnClick(w.reset),
	).Align(f.AlignCenter).Gap(12).Padding(12, 18).NoShrink()
	conversation := f.FlexColumn(
		label("you", steel), f.Text(replay.Prompt).FontSize(16).Color(ink),
		label("zarlcode", mauve), f.Text(replay.Response).FontSize(16).Color(ink),
	).Gap(7).Padding(18, 20).NoShrink()
	bar := f.FlexRow(label("activity", steel), label("", muted).ID("totals").BindText(w.totals), space(),
		f.Button("collapse").BindText(w.groupLabel).Variant(f.Ghost).OnClick(w.group),
		f.Button("live").ID("live").BindText(w.jump).Variant(f.Secondary).OnClick(w.live),
	).Gap(10).Align(f.AlignCenter).Padding(6, 14).NoShrink()
	activity := f.FlexColumn(conversation, rule(), bar, rule(),
		f.FlexColumn(label("Press play to trace the simulated tool calls.", muted)).Padding(20).BindVisible(w.empty),
		w.activity(),
	).BindVisible(w.main).MinWidth(f.Px(0)).Grow(1).Basis(f.Px(0))
	body := f.FlexRow(activity, w.inspector()).Grow(1).Basis(f.Px(0)).MinHeight(f.Px(0))
	footer := f.FlexColumn(
		f.Textarea().ID("draft").AccessibleName("Local draft").Placeholder("Write a local draft…").Fluid().Height(f.Px(64)).WithFontFamily(f.MonospaceFont),
		f.FlexRow(label("draft only  /  no provider", muted), space(), label("esc  stop", muted),
			f.Button("inspector").ID("switch-pane").BindText(w.paneLabel).Variant(f.Ghost).OnClick(func() { w.setInspector(!w.panel.Get()) }),
		).Align(f.AlignCenter).Gap(16),
	).Padding(12, 18, 6, 18).Gap(5).NoShrink()
	return f.FlexColumn(header, rule(), body, rule(), footer).Background(f.Solid(carbon))
}

func (w *workbench) setInspector(open bool) {
	if !w.narrow {
		w.inspectorHidden = !open
	}
	w.panel.Set(open)
	w.main.Set(!open || !w.narrow)
	switch {
	case !open:
		w.paneLabel.Set("show inspector")
	case w.narrow:
		w.paneLabel.Set("back to activity")
	default:
		w.paneLabel.Set("hide inspector")
	}
}

func (w *workbench) status() {
	state, action := "ready", "play"
	switch {
	case w.player.Done():
		state, action = "done", "replay"
	case w.stopped:
		state, action = "stopped", "restart"
	case w.playing:
		state, action = "running", "pause"
	case w.player.Events() > 0:
		state, action = "paused", "resume"
	}
	w.state.Set(state)
	w.toggle.Set(action)
	w.totals.Set(fmt.Sprintf("%d/%d  ·  %d failed", w.player.Completed(), w.player.Calls(), w.player.Failures()))
	w.hasFailure.Set(w.player.Failures() > 0)
	if w.following {
		w.jump.Set("live")
	} else {
		w.jump.Set(fmt.Sprintf("live +%d", w.player.Count()-w.pinnedCount))
	}
}

func (w *workbench) togglePlayback() {
	if w.player.Done() || w.stopped {
		if !w.resetPlayer() {
			return
		}
	}
	w.playing = !w.playing
	w.next = time.Time{}
	w.status()
}

func (w *workbench) stop() {
	if !w.player.Done() {
		w.playing = false
		w.stopped = true
		w.status()
	}
}
func (w *workbench) reset() { w.resetPlayer() }
func (w *workbench) resetPlayer() bool {
	w.playing = false
	p, err := replay.New(w.history, w.player.Calls())
	if err != nil {
		w.fail(err)
		return false
	}
	w.player = p
	w.stopped = false
	w.showDiff = false
	w.list.Select(-1)
	w.list.SetCount(w.count())
	w.empty.Set(w.count() == 0)
	w.live()
	return true
}
func (w *workbench) fail(err error) {
	w.stop()
	w.setInspector(true)
	w.heading.Set("replay error")
	w.details.Set(err.Error())
}
func (w *workbench) update(now time.Time) bool {
	if !w.playing || now.Before(w.next) {
		return false
	}
	w.next = now.Add(30 * time.Millisecond)
	if w.following && w.list.Count() > 0 && w.list.RowBounds(w.list.Count()-1).H == 0 && w.player.Events() > 0 && w.main.Get() {
		w.pin()
	}
	for range 4 {
		if err := w.player.Step(); err != nil {
			w.fail(err)
			return true
		}
		if w.player.Done() {
			w.playing = false
			break
		}
	}
	if n := w.count(); w.list.Count() != n {
		w.list.SetCount(n)
		w.empty.Set(n == 0)
	}
	if w.following {
		w.list.Reveal(w.count() - 1)
	}
	w.status()
	w.inspect()
	return true
}
