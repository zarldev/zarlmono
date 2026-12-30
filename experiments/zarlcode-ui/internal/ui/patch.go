package ui

import (
	"strconv"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

// The gutter is paint only: it never enters copied text or accessible patch
// content. Deletions show the old line; other lines show the new line.
type patchRow struct {
	number int
	marked bool
	gutter bool
}

func (p patchRow) inset(scale float64) float64 {
	if p.gutter {
		return 48 * scale
	}
	return 0
}

func hunkStart(field string, sign byte) int {
	start, _, _ := strings.Cut(field, ",")
	if len(start) < 2 || start[0] != sign {
		return 0
	}
	n, err := strconv.Atoi(start[1:])
	if err != nil || n < 0 || n > 1<<31-1 {
		return 0
	}
	return n
}

func (d *detailRows) patch(text string) {
	var oldLine, newLine int
	for raw := range strings.SplitSeq(text, "\n") {
		if len(d.rows) >= 3500 {
			break
		}
		shade := ink
		row := patchRow{}
		header := false
		switch {
		case strings.HasPrefix(raw, "@@ "):
			header, shade = true, mauve
			oldLine, newLine = 0, 0
			if fields := strings.Fields(raw); len(fields) >= 4 && fields[3] == "@@" {
				oldLine, newLine = hunkStart(fields[1], '-'), hunkStart(fields[2], '+')
			}
		case strings.HasPrefix(raw, "diff --git "):
			header, shade = true, steel
			oldLine, newLine = 0, 0
		case oldLine == 0 && newLine == 0 && (strings.HasPrefix(raw, "--- ") || strings.HasPrefix(raw, "+++ ") || strings.HasPrefix(raw, "index ")):
			shade = muted
		case strings.HasPrefix(raw, "+"):
			row.number, row.marked, shade = newLine, true, sage
			if newLine > 0 {
				newLine++
			}
		case strings.HasPrefix(raw, "-"):
			row.number, row.marked, shade = oldLine, true, salmon
			if oldLine > 0 {
				oldLine++
			}
		case strings.HasPrefix(raw, " ") && newLine > 0:
			row.number = newLine
			newLine++
			oldLine++
		}
		start := len(d.rows)
		row.gutter = row.number > 0 && d.columns >= 32
		if row.gutter {
			d.columns -= 6
		}
		d.add(raw, shade, header)
		if row.gutter {
			d.columns += 6
		}
		for i := start; i < len(d.rows) && i < 3500; i++ {
			d.rows[i].patch = row
			row.number = 0 // Continuations keep the indent without a second number.
		}
	}
}

func (l line) paintPatch(r *f.Renderer, b f.Rect) {
	if l.patch.marked {
		wash := l.tint
		wash.A = 24
		r.Fill(b, 0, wash)
		r.Fill(f.Rect{X: b.X, Y: b.Y, W: 2, H: b.H}, 0, l.tint)
	}
	if l.patch.gutter && l.patch.number != 0 {
		b.X += detailTextInset
		b.W = l.patch.inset(r.TextScale()) - spaceXS
		number := strconv.Itoa(l.patch.number)
		width, _ := r.Measure(number, metaSize, 400)
		if width <= b.W {
			b.X += b.W - width
			r.Text(b, number, metaSize, 400, muted, false)
		}
	}
}
