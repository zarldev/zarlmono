package ui

import (
	"fmt"
	"image/color"
	"path/filepath"
	"slices"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
)

// Picker rows reference stable open slots or a workspace-scoped recent record.
// They never own a runner, a transcript, or a draft.
type sessionChoice struct {
	slot                 int // -1 for saved history
	record               int
	title, state, detail string
	shade                color.NRGBA
}

const previewSessions = 3

type sessionPicker struct {
	query, counts, root                    *f.Property[string]
	runningOnly, attentionOnly, unreadOnly *f.Property[bool]
	canRename, hasSessions                 *f.Property[bool]
	choices                                []sessionChoice
	checked                                []pickerTarget
	openLabel, selectionHint               *f.Property[string]
	canOpen                                *f.Property[bool]
	expanded                               bool
	canExpand                              *f.Property[bool]
	expandLabel                            *f.Property[string]
}

func (p *sessionPicker) filtered() bool {
	return p.runningOnly.Get() || p.attentionOnly.Get() || p.unreadOnly.Get() || strings.TrimSpace(p.query.Get()) != ""
}

// Neither open slots nor indices into the welcome page's recent snapshot
// change when the filtered list is rebuilt. Keep them in check order.
type pickerTarget struct {
	slot, record int
}

func (row sessionChoice) target() pickerTarget {
	return pickerTarget{slot: row.slot, record: row.record}
}

func (p *startPage) setChecked(rows []pickerTarget) {
	p.checked = rows
	p.syncSelectionHint()
	p.canOpen.Set(len(rows) > 0 && p.result == nil)
	if len(rows) == 0 {
		p.openLabel.Set("Open selected")
	} else {
		p.openLabel.Set(fmt.Sprintf("Open %d session%s", len(rows), plural(len(rows))))
	}
}

func (p *sessionPicker) syncSelectionHint() {
	hidden := len(p.checked)
	for _, row := range p.choices {
		if hidden == 0 {
			break
		}
		if slices.Contains(p.checked, row.target()) {
			hidden--
		}
	}
	switch {
	case hidden == 0:
		p.selectionHint.Set("")
	case p.filtered():
		p.selectionHint.Set(fmt.Sprintf("%d selected outside this filter", hidden))
	default:
		p.selectionHint.Set(fmt.Sprintf("%d selected outside this preview", hidden))
	}
}

func (c *chats) toggleChoice(i int) {
	p := &c.startPage
	if p.result != nil || i < 0 || i >= len(p.choices) {
		return
	}
	row := p.choices[i]
	p.list.Select(i)
	p.canRename.Set(row.slot >= 0)
	if j := slices.Index(p.checked, row.target()); j >= 0 {
		p.setChecked(slices.Delete(p.checked, j, j+1))
		if !p.expanded && !p.filtered() && len(p.choices) > previewSessions {
			p.list.Select(-1)
			c.refreshPicker()
		}
	} else {
		p.setChecked(append(p.checked, row.target()))
	}
}

// The sidebar and picker share the same live facts. Snapshot counts when the
// runner changes, never while painting a row or searching saved history.
type sessionActivity struct {
	agents, jobs, queued int
	waiting              bool
}

func (s *conversation) syncTurnActivity() {
	a := &s.activity
	a.agents, a.waiting = 0, false
	if s.thread.Busy() {
		d := s.thread.Delegation()
		a.agents = d.Active + d.Starting
		_, calls := s.thread.RunningCall()
		a.waiting = calls == 0 && a.agents == 0 && s.thread.Reply() == ""
	}
}

func (a sessionActivity) summary() string {
	var parts []string
	if a.agents > 0 {
		parts = append(parts, fmt.Sprintf("%d agent%s", a.agents, plural(a.agents)))
	}
	if a.jobs == 1 {
		parts = append(parts, "1 process")
	} else if a.jobs > 1 {
		parts = append(parts, fmt.Sprintf("%d processes", a.jobs))
	}
	if a.queued > 0 {
		parts = append(parts, fmt.Sprintf("%d queued", a.queued))
	}
	return strings.Join(parts, " · ")
}

func (s *conversation) sessionState(draft bool) (string, color.NRGBA) {
	switch {
	case s.failedProcess != "":
		return "Process failed", salmon
	case s.thread.Busy():
		if s.thread.Status() == "stopping" {
			return "Stopping", amber
		}
		if s.activity.waiting {
			return "Waiting", amber
		}
		return "Running", amber
	case s.thread.FailedPrompt() != "":
		if s.thread.Status() == "stopped" {
			return "Stopped", muted
		}
		return "Needs attention", salmon
	case s.failedCall != 0:
		return "Needs attention", salmon
	case s.nameError:
		return "Name not saved", salmon
	case s.unread:
		return "Completed", sage
	case s.activity.jobs > 0:
		return "Running", amber
	case s.activity.queued > 0:
		return "Paused", amber
	case draft || s.images.active():
		return "Draft", steel
	default:
		return "Open", muted
	}
}

func (c *chats) openChoice(slot int) sessionChoice {
	s := &c.items[slot]
	draft := s.draft
	if c.current == slot {
		draft = c.draft.Get()
	}
	state, shade := s.sessionState(draft != "")
	choice := sessionChoice{slot: slot, record: -1, title: s.title, state: state, shade: shade}
	if slot == c.current {
		choice.state = "Current · " + choice.state
	}
	location := workspaceName(s.binding.root, s.binding.branch)
	if s.binding.removed || s.binding.readOnly || s.binding.managed.Root != "" {
		location = s.binding.label()
	}
	choice.detail = location
	if model := s.thread.ModelLabel(""); model != "" {
		choice.detail += "  ·  " + model
	}
	if work := s.activity.summary(); work != "" {
		choice.detail = work + "  ·  " + choice.detail
	}
	return choice
}

// Show less is a limit on suggestions, never on the user's selection.
// Keep the existing order so toggling the preview does not shuffle sessions.
func (p *startPage) preview(active int, highlighted sessionChoice) {
	if p.filtered() || len(p.choices) <= previewSessions {
		p.canExpand.Set(false)
		return
	}
	keep := make(map[pickerTarget]bool, len(p.checked)+2)
	for _, target := range p.checked {
		keep[target] = true
	}
	if p.list.Selected() >= 0 {
		keep[highlighted.target()] = true
	}
	reserved := 0
	for _, row := range p.choices {
		if row.slot == active || keep[row.target()] {
			reserved++
		}
	}
	p.canExpand.Set(len(p.choices) > reserved)
	free := previewSessions - reserved
	if p.expanded {
		return
	}
	visible := p.choices[:0]
	for _, row := range p.choices {
		if row.slot != active && !keep[row.target()] {
			if free <= 0 {
				continue
			}
			free--
		}
		visible = append(visible, row)
	}
	p.choices = visible
}

// Running rows precede idle rows; within either group retain sidebar order.
// Keep focus on the same identity when a run settles during navigation.
func (c *chats) refreshPicker() {
	p := &c.startPage
	previous := p.list.Selected()
	var selected sessionChoice
	if previous >= 0 && previous < len(p.choices) {
		selected = p.choices[previous]
	}
	p.choices = p.choices[:0]
	query := strings.ToLower(strings.TrimSpace(p.query.Get()))
	matches := func(row sessionChoice) bool {
		return query == "" || strings.Contains(strings.ToLower(row.title+" "+row.detail+" "+row.state), query)
	}
	openIDs := make(map[string]bool, len(c.open))
	openSources := make(map[string]string)
	runningOnly, attentionOnly, unreadOnly := p.runningOnly.Get(), p.attentionOnly.Get(), p.unreadOnly.Get()
	liveOnly := runningOnly || attentionOnly || unreadOnly
	var running, open, saved int
	for _, busy := range []bool{true, false} {
		for _, slot := range c.open {
			s := &c.items[slot]
			if (s.thread.Busy() || s.activity.jobs > 0) != busy {
				continue
			}
			attention := s.needsAttention()
			if len(c.open) == 1 && !busy && !attention && !s.unread && !s.named && s.thread.Len() == 0 && s.sourceID == "" && c.draft.Get() == "" && !s.images.active() && !c.terminalInUse(slot) {
				continue
			}
			open++
			if busy {
				running++
			}
			if id := s.recordID(); id != "" {
				openIDs[id] = true
			}
			// The first continuation may finish saving while the picker is open,
			// after the workspace summaries were read.
			if s.sourceID != "" && s.thread.SavedID() != "" {
				openSources[s.sourceID] = s.title
			}
			if runningOnly && !busy || attentionOnly && !attention || unreadOnly && !s.unread {
				continue
			}
			row := c.openChoice(slot)
			if matches(row) || strings.Contains(strings.ToLower(s.binding.root), query) {
				p.choices = append(p.choices, row)
			}
		}
	}
	for i, row := range p.recent {
		if openIDs[row.ID] || (!row.Pinned && !row.HasDraft && openSources[row.ID] == recentTitle(row)) {
			continue
		}
		saved++
		if liveOnly {
			continue
		}
		title := recentTitle(row)
		if row.Pinned {
			title = "◆  " + title
		}
		entry := sessionChoice{slot: -1, record: i, title: title, state: "Saved · " + row.UpdatedAt.Local().Format("02 Jan 15:04"), shade: muted,
			detail: fmt.Sprintf("%s  ·  %s  ·  %d messages", p.fileLabel(i), row.Model, row.MessageCount)}
		if matches(entry) {
			p.choices = append(p.choices, entry)
		}
	}
	var counts []string
	if open > 0 {
		counts = append(counts, fmt.Sprintf("%d open", open))
	}
	if running > 0 {
		counts = append(counts, fmt.Sprintf("%d running", running))
	}
	if saved > 0 {
		counts = append(counts, fmt.Sprintf("%d saved", saved))
	}
	totals := strings.Join(counts, "  ·  ")
	if len(p.choices) == 0 && p.filtered() {
		totals = "No matching sessions"
	}
	p.counts.Set(totals)
	p.hasSessions.Set(open+saved > 0 || p.filtered())
	// Preview only after matching and counting. Search and status filters
	// always cover the whole workspace, independent of the preview limit.
	p.preview(c.current, selected)
	p.syncSelectionHint()
	p.root.Set(transcript.EscapeToolInputControls(filepath.Base(c.launch.Root)))
	workspace, _ := c.inspector.ui.Lookup("start-workspace")
	workspace.Tooltip = transcript.EscapeToolInputControls(filepath.Clean(c.launch.Root))
	p.list.SetCount(len(p.choices))
	p.list.Root().Flex.MaxHeight = f.TextPx(float64(max(1, len(p.choices)) * pickerRowHeight))
	index := -1
	for i, row := range p.choices {
		if previous >= 0 && row.slot == selected.slot && row.record == selected.record {
			index = i
			break
		}
		if row.slot == c.current {
			index = i
		}
	}
	if index < 0 && len(p.choices) != 0 {
		index = 0
	}
	p.list.Select(index)
	p.canRename.Set(index >= 0 && p.choices[index].slot >= 0)
}

// A resumed source and its first saved continuation have distinct IDs.
func (s *conversation) recordID() string {
	if id := s.thread.SavedID(); id != "" {
		return id
	}
	return s.sourceID
}

func (c *chats) activateChoice(u *f.UI, i int) {
	p := &c.startPage
	if len(p.checked) > 0 {
		c.openChoices(u, p.checked)
	} else if i >= 0 && i < len(p.choices) {
		c.openChoices(u, []pickerTarget{p.choices[i].target()})
	}
}

func (c *chats) pickerKey(u *f.UI, k f.Key, mod f.Modifiers) bool {
	p := &c.startPage
	switch {
	case k == f.KeyEscape:
		c.welcome(u, false)
	case k == f.KeyDown && (u.Focused() == "start-prompt" || u.Focused() == "session-search") && len(p.choices) > 0:
		u.FocusWidget("recent")
		p.list.Select(0)
		p.canRename.Set(p.choices[0].slot >= 0)
	case k == f.KeyEnter && u.Focused() == "session-search":
		c.activateChoice(u, p.list.Selected())
	case k == f.KeyEnter && (mod.Control || mod.Meta) && u.Focused() == "start-prompt":
		c.beginPrompt(u)
	default:
		return false
	}
	return true
}

func (c *chats) pickerFilters() f.Element {
	p := &c.startPage
	filter := func(id, text string, icon lucide.Icon, checked *f.Property[bool]) f.Element {
		return f.NewToggle(text, f.ToggleProps{Variant: f.Ghost, IconOnly: true, Icons: f.IconSlots{Leading: icon}}).
			ID(id).AccessibleName(text).WithTooltip(text).Small().Size(40, 30).BindChecked(checked).BindEnabled(p.enabled).OnChange(func(active bool) {
			// Status filters are alternatives; press the active one again to show all.
			p.runningOnly.Set(active && checked == p.runningOnly)
			p.attentionOnly.Set(active && checked == p.attentionOnly)
			p.unreadOnly.Set(active && checked == p.unreadOnly)
			p.list.Select(-1)
			c.refreshPicker()
		})
	}
	return f.FlexRow(
		filter("running-only", "Running", lucide.Play, p.runningOnly),
		filter("needs-attention", "Needs attention", lucide.TriangleAlert, p.attentionOnly),
		filter("unread-results", "Unread", lucide.Mail, p.unreadOnly),
	).Align(f.AlignCenter).Gap(spaceXS).NoShrink()
}

const pickerRowHeight = 50

func (c *chats) pickerList(u *f.UI) f.Element {
	p := &c.startPage
	return f.NewVirtualList(f.VirtualListOptions{RowHeight: pickerRowHeight,
		AccessibleLabel: func(i int) string {
			row := p.choices[i]
			label := row.title + ", " + row.detail + ", " + row.state
			if slices.Contains(p.checked, row.target()) {
				return label + ", checked"
			}
			return label + ", unchecked"
		},
		OnSelect:   func(i int) { p.canRename.Set(i >= 0 && i < len(p.choices) && p.choices[i].slot >= 0) },
		OnActivate: func(i int) { c.activateChoice(u, i) },
		OnKey: func(i int, k f.Key, _ f.Modifiers) bool {
			if k != f.KeySpace {
				return false
			}
			c.toggleChoice(i)
			return true
		},
		OnPress: func(i int, x, _ float64) bool {
			bounds, _ := u.Bounds("recent")
			if x >= bounds.X+bounds.W-48 || len(p.checked) > 0 {
				c.toggleChoice(i)
				u.FocusWidget("recent")
			} else {
				c.activateChoice(u, i)
			}
			return true
		},
		Paint: func(r *f.Renderer, i int, b f.Rect, state f.VirtualRowState) {
			row := p.choices[i]
			b.H -= 2
			checked := slices.Contains(p.checked, row.target())
			if checked {
				r.Fill(b, 0, selection)
			} else if state.Selected || state.Focused || state.Hovered {
				r.Fill(b, 0, raised)
			}
			if state.Focused {
				r.Fill(f.Rect{X: b.X, Y: b.Y + spaceSM, W: 2, H: b.H - 2*spaceSM}, 0, focus)
			}
			x, y := b.X+b.W-28, b.Y+b.H/2
			box := f.Rect{X: x - 9, Y: y - 9, W: 18, H: 18}
			if checked {
				r.Fill(box, 5, steel)
				r.Stroke([][2]float64{{x - 5, y}, {x - 1, y + 4}, {x + 5, y - 4}}, 2, carbon)
			} else {
				r.Fill(box, 5, muted)
				r.Fill(f.Rect{X: x - 8, Y: y - 8, W: 16, H: 16}, 4, carbon)
			}
			// Keep the status and checkbox on one axis, independent of title length.
			b.X += spaceMD
			b.W -= spaceMD + 48
			measure := rendererTextWidth(r, metaSize, 500)
			status := row.state
			if row.record >= 0 {
				status = strings.TrimPrefix(status, "Saved · ")
			}
			status, _ = fitToolText(status, b.W/2, measure)
			width := measure(status)
			badge := b
			badge.X += b.W - width
			badge.W = width
			r.Text(badge, status, metaSize, 500, row.shade, false)
			b.W -= width + 2*spaceMD
			// Keep history metadata searchable and accessible, but reveal it
			// visually only for the row being examined.
			showDetail := state.Hovered || state.Focused || (row.slot >= 0 && row.detail != p.root.Get())
			if showDetail {
				b.Y += spaceXS
				b.H = (b.H - 2*spaceXS) / 2
			}
			title, _ := fitToolText(row.title, b.W, rendererTextWidth(r, 15, headingWeight))
			r.Text(b, title, 15, headingWeight, ink, false)
			if !showDetail {
				return
			}
			b.Y += b.H
			detail, _ := fitToolText(row.detail, b.W, rendererTextWidth(r, metaSize, 400))
			r.Text(b, detail, metaSize, 400, muted, false)
		},
	}).ID("recent").Into(&p.list).BindVisible(p.hasSessions).Grow(1).MinHeight(f.TextPx(pickerRowHeight)).Basis(f.Px(0))
}
