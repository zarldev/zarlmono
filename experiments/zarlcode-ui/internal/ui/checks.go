package ui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/command"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

func (c *chats) checksAction() workbenchAction {
	return workbenchAction{
		Descriptor: command.Descriptor{ID: "inspector.checks", Slash: "/checks", Title: "Review recorded checks"},
		run:        func(c *chats, _ *f.UI) { c.openChecks() },
	}
}

func (c *chats) openChecks() {
	c.openReview(reviewFilter{name: "Checks", checks: true})
}

// These buckets describe the check classifier’s process evidence, not test
// results, output text, or coverage. Restored calls may lack exit metadata.
type checkTally struct {
	zero, nonzero, running, timedOut, skipped, unknown int
}

func (t *checkTally) record(check session.Check) {
	switch check.Status {
	case "running":
		t.running++
	case "skipped":
		t.skipped++
	case "timed out":
		t.timedOut++
	default:
		if number, ok := strings.CutPrefix(check.Status, "exit "); ok {
			if code, err := strconv.Atoi(number); err == nil {
				if code == 0 {
					t.zero++
				} else {
					t.nonzero++
				}
				return
			}
		}
		t.unknown++
	}
}

func (t checkTally) total() int {
	return t.zero + t.nonzero + t.running + t.timedOut + t.skipped + t.unknown
}

func (c *chats) checkDetail(rows *detailRows) (string, int) {
	d := &c.inspector.directory
	s := &c.items[c.current]
	d.reviewIDs = d.reviewIDs[:0]
	selected := -1
	var chosen session.Check
	var occurrence session.Call
	for id := s.thread.CallCount(); id > 0; id-- {
		call := s.thread.Tool(id)
		if !s.filter.matchesTask(call) {
			continue
		}
		check, ok := call.Check()
		if !ok {
			continue
		}
		if selected < 0 || s.filter.call == id {
			selected, chosen, occurrence = len(d.reviewIDs), check, call
		}
		d.reviewIDs = append(d.reviewIDs, id)
		label := ansi.Truncate(strings.Join(strings.Fields(check.Command), " "), 140, "…")
		d.labels = append(d.labels, fmt.Sprintf("#%d · %s · %s", id, check.Status, label))
	}
	heading := fmt.Sprintf("%s · %d", s.filter.name, len(d.reviewIDs))
	if selected < 0 {
		if s.filter.run {
			rows.add("No recognized check commands attributed to this run.", muted, false)
		} else {
			rows.add("No recognized check commands in this session.", muted, false)
		}
		return heading, selected
	}
	id := d.reviewIDs[selected]
	rows.rows = append(rows.rows, line{call: id, heading: true, tint: steel, text: fmt.Sprintf("↗ Inspect #%d", id)})
	rows.title(chosen.Status)
	rows.checkPreview("$ " + chosen.Command)
	if occurrence.SkipReason != "" {
		rows.checkPreview(occurrence.SkipReason)
	}
	if occurrence.Failure != "" {
		rows.title("Tool error")
		rows.checkPreview(occurrence.Failure)
	}
	if occurrence.Output != "" {
		rows.title("Recorded output (not exit evidence)")
		rows.checkPreview(occurrence.Output)
	} else {
		rows.add("No recorded output.", muted, false)
	}
	return heading, selected
}

// Keep review excerpts small even for long single lines or many short rows.
// The linked occurrence retains its normal inspector views.
func (d *detailRows) checkPreview(text string) {
	const maxBytes, maxLines = 4 << 10, 24
	clipped := len(text) > maxBytes
	if clipped {
		cut := maxBytes
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	lines := 0
	for row := range strings.SplitSeq(strings.TrimRight(text, "\n"), "\n") {
		if lines == maxLines {
			clipped = true
			break
		}
		d.add(row, ink, false)
		lines++
	}
	if clipped {
		d.add("[review preview truncated]", muted, false)
	}
}
