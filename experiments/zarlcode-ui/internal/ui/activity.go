package ui

import (
	"fmt"
	"image/color"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/replay"
)

func (w *workbench) count() int {
	n := w.player.Count()
	if !w.collapsed {
		return n
	}
	return (w.history+3)/4 + (n-w.history+3)/4
}
func (w *workbench) source(index int) int {
	if !w.collapsed {
		return index
	}
	groups := (w.history + 3) / 4
	if index < groups {
		return index * 4
	}
	return w.history + 4*(index-groups)
}
func (w *workbench) group() {
	w.collapsed = !w.collapsed
	if w.collapsed {
		w.groupLabel.Set("expand")
	} else {
		w.groupLabel.Set("collapse")
	}
	w.list.SetCount(w.count())
	idx := w.selected
	if idx >= 0 && w.collapsed {
		if idx < w.history {
			idx /= 4
		} else {
			idx = (w.history+3)/4 + (idx-w.history)/4
		}
	}
	w.list.Select(idx)
	if w.following {
		w.list.Reveal(w.count() - 1)
	}
}
func (w *workbench) pin() {
	if w.following {
		w.following = false
		w.pinnedCount = w.player.Count()
	}
}
func (w *workbench) selectRow(index int) {
	if index < 0 {
		return
	}
	w.pin()
	w.selected = w.source(index)
	w.showDiff = false
	if w.narrow {
		w.setInspector(true)
	}
	w.status()
	w.inspect()
}
func (w *workbench) live() {
	w.following = true
	w.selected = -1
	w.showDiff = false
	w.list.Select(-1)
	w.list.Reveal(w.count() - 1)
	w.status()
	w.inspect()
}
func (w *workbench) activity() f.Element {
	return f.NewVirtualList(f.VirtualListOptions{
		RowHeight: 32, Count: w.count(), FontFamily: f.MonospaceFont,
		Paint: w.paintRow, OnSelect: w.selectRow, OnActivate: w.selectRow,
		AccessibleLabel: func(i int) string {
			row := w.player.Row(w.source(i))
			text, _ := result(row)
			return row.Tool + " " + row.Input + " " + text
		},
	}).ID("activity").Into(&w.list).Grow(1).Basis(f.Px(0)).MinHeight(f.Px(0))
}

func result(row replay.Row) (string, color.NRGBA) {
	switch {
	case !row.Done:
		return "running", amber
	case row.Failed:
		return "failed", salmon
	default:
		return "ok", sage
	}
}

func (w *workbench) paintRow(r *f.Renderer, index int, b f.Rect, s f.VirtualRowState) {
	i := w.source(index)
	row := w.player.Row(i)
	switch {
	case s.Selected:
		r.Fill(b, 0, selection)
		r.Fill(f.Rect{X: b.X, Y: b.Y, W: 3, H: b.H}, 0, focus)
	case s.Hovered:
		r.Fill(b, 0, graphite)
	case !row.Nested:
		r.Fill(b, 0, raised)
	}
	text := func(x, width float64, str string, c color.NRGBA) {
		if width > 0 {
			r.Text(f.Rect{X: b.X + x, Y: b.Y, W: width, H: b.H}, str, 13, 400, c, false)
		}
	}
	indent := float64(0)
	if row.Nested {
		indent = 15
	}
	nameColor := ink
	if !row.Nested {
		nameColor = mauve
	}
	text(18, 50, fmt.Sprintf("%04d", i+1), muted)
	text(72+indent, 76, row.Tool, nameColor)
	end := b.W - 98
	if b.W > 590 {
		end -= 74
		if row.Done {
			text(b.W-82, 76, fmt.Sprintf("%d ms", row.Millis), muted)
		}
	}
	text(165, end-172, row.Input, steel)
	status, c := result(row)
	text(end, 78, status, c)
}

func (w *workbench) inspector() f.Element {
	return f.FlexColumn(
		f.FlexRow(label("inspector", steel), space(),
			f.Button("output").Variant(f.Ghost).OnClick(func() { w.showDiff = false; w.inspect() }),
			f.Button("diff").Variant(f.Outline).BindEnabled(w.hasDiff).OnClick(func() { w.showDiff = true; w.inspect() }),
			f.Button("hide").AccessibleName("Hide inspector").Variant(f.Ghost).OnClick(func() { w.setInspector(false) }),
		).Align(f.AlignCenter).Gap(8), rule(),
		label("", mauve).ID("heading").BindText(w.heading),
		f.NewTextView(f.TextViewOptions{}).ID("detail").BindText(w.details).Grow(1).Basis(f.Px(0)),
		f.Button("inspect first failure").Variant(f.Outline).BindEnabled(w.hasFailure).OnClick(w.firstFailure),
	).Padding(16).Gap(14).Width(f.Px(384)).Grow(0.001).Background(f.Solid(raised)).BindVisible(w.panel)
}

func (w *workbench) firstFailure() {
	if w.player.Failures() == 0 {
		return
	}
	if w.collapsed {
		w.group()
	}
	index := w.history + 2
	w.list.Select(index)
	w.selectRow(index)
}

func (w *workbench) inspect() {
	idx := w.selected
	if idx < 0 {
		idx = w.player.Count() - 1
	}
	if idx < 0 {
		w.heading.Set("session recovery  /  fixture")
		w.details.Set("01  reproduce the failure\n02  inspect the patch\n03  verify the fix\n\nSelect a call to pin its output.\nUse live to follow the replay.\n\nNo commands will run.")
		w.hasDiff.Set(false)
		return
	}
	row := w.player.Row(idx)
	status, _ := result(row)
	w.heading.Set(fmt.Sprintf("%04d  /  %s  /  %s", idx+1, row.Tool, status))
	w.hasDiff.Set(row.Diff != "")
	if w.showDiff && row.Diff != "" {
		w.details.Set(row.Diff)
		return
	}
	text := row.Input + "\n\n" + row.Output
	if row.Done {
		text += fmt.Sprintf("\n\n%d ms  ·  %s", row.Millis, row.ID)
	}
	w.details.Set(text)
}
