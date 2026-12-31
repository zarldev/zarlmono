package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

const processRowHeight = 48

// processView owns presentation for the visible Processes tab. The panel
// retains a bounded tail and reader position for each visited process.
type processView struct {
	jobs    []code.ProcessInfo
	exits   map[code.ProcessID]time.Time
	session int
	active  bool

	catchTarget float64 // end offset of the toolkit scroll; zero when not catching up
	align       int     // settle the restored offset through the pending layout
	alignedY    float64 // don't restore if the reader moved in the meantime
	alignEnd    bool
	alignY      float64
	displayed   string
}

type processReadKey struct {
	session int
	id      string
}

type processReader struct {
	tail      session.ProcessTail
	output    string
	y         float64
	seen      bool
	following bool
	unread    bool
}

func processTitle(p code.ProcessInfo) string {
	return strings.Join(strings.Fields(transcript.RedactToolInputText(ansi.Strip(p.Command))), " ")
}

func processCaption(p code.ProcessInfo) (string, string, ActivityState) {
	status, state := "running", ActivityStates.RUNNING
	if !p.Running {
		status, state = fmt.Sprintf("exit %d", p.ExitCode), ActivityStates.DONE
		if p.ExitCode != 0 {
			state = ActivityStates.FAILED
		}
	}
	lines := p.StdoutLines + p.StderrLines
	return status, fmt.Sprintf("PID %d · %d line%s", p.PID, lines, plural(int(lines))), state
}

func (c *chats) processRows() f.Element {
	i := &c.inspector
	return f.NewVirtualList(f.VirtualListOptions{RowHeight: processRowHeight,
		AccessibleLabel: func(index int) string {
			p := i.process.jobs[index]
			status, detail, _ := processCaption(p)
			return processTitle(p) + ", " + status + ", " + detail
		},
		OnSelect: func(index int) {
			if index >= 0 && index < len(i.process.jobs) {
				c.items[c.current].processID = i.process.jobs[index].ID.String()
				c.syncInspector()
			}
		},
		Paint: func(r *f.Renderer, index int, b f.Rect, s f.VirtualRowState) {
			p := i.process.jobs[index]
			status, detail, state := processCaption(p)
			shade := visualStatus(state).Color
			if started, ok := i.process.exits[p.ID]; ok && !i.ui.ReducedMotion {
				shade = motionTint(shade, ink, started, time.Now())
			}
			paintStatusRow(r, b, s, s.Selected, processTitle(p), status, detail, shade)
		}}).ID("process-list").Into(&i.processList).Height(f.Px(processRowHeight)).BindVisible(i.processes)
}

// Cache job summaries for other sessions. Never advance their log or preview
// cursors. An idle session needs another check only while a job is running.
func (s *conversation) countJobs(jobs []code.ProcessInfo) {
	s.activity.jobs = 0
	s.jobsDue = time.Time{}
	s.failedProcess = ""
	for _, job := range jobs {
		if job.Running {
			s.activity.jobs++
		} else if job.ExitCode != 0 && s.failedProcess == "" {
			s.failedProcess = job.ID.String()
		}
	}
	if s.activity.jobs > 0 {
		s.jobsDue = time.Now().Add(500 * time.Millisecond)
	}
}

func (c *chats) syncProcesses(selected bool) {
	i := &c.inspector
	s := &c.items[c.current]
	jobs := s.thread.Processes()
	s.countJobs(jobs)
	for key := range i.processReaders {
		if key.session == c.current {
			if processIndex(jobs, key.id) < 0 {
				delete(i.processReaders, key)
			}
		} else if !slices.Contains(c.open, key.session) {
			delete(i.processReaders, key)
		}
	}
	count := s.activity.jobs
	i.jobs.Set(countedTab("Processes", count))
	i.showJobs.Set(count > 0 && !i.visible.Get())
	if count > 0 {
		i.poll = true
		i.next = time.Now().Add(250 * time.Millisecond)
	}
	if i.process.active && (!selected || !i.visible.Get() || i.process.session != c.current) {
		c.rememberProcessReader()
		i.showProcessLinks.Set(false)
		if c.mark.owner == "inspect-body" {
			c.mark.clear()
		}
		i.processList.SetCount(0)
		i.process = processView{}
		i.newOutput.Set(false)
	}
	// When collapsed, update only the shortcut, never discover or open previews.
	if !i.visible.Get() {
		return
	}
	c.syncPreview(jobs)
	if !selected {
		return
	}
	if !i.process.active {
		i.process = processView{active: true, session: c.current}
		i.processList.Select(-1)
	}
	c.orderProcessRows(jobs)
	// Keep the selected log close to its command; scroll after three rows.
	list := i.processList.Root()
	list.Flex.Height = f.Px(float64(processRowHeight * min(len(jobs), 3)))
	if i.processList.Count() != len(jobs) {
		i.processList.SetCount(len(jobs))
	}
}

func (c *chats) orderProcessRows(jobs []code.ProcessInfo) {
	p := &c.inspector.process
	positions := make(map[code.ProcessID]int, len(p.jobs))
	for index, job := range p.jobs {
		positions[job.ID] = index
	}
	// Running jobs lead on entry. Once visible, keep existing jobs in place
	// across status changes, appending new jobs without displacing the reader.
	slices.SortStableFunc(jobs, func(a, b code.ProcessInfo) int {
		ai, aSeen := positions[a.ID]
		bi, bSeen := positions[b.ID]
		switch {
		case aSeen && bSeen:
			return ai - bi
		case aSeen || bSeen:
			if aSeen {
				return -1
			}
			return 1
		case a.Running != b.Running:
			if a.Running {
				return -1
			}
			return 1
		default:
			return b.StartedAt.Compare(a.StartedAt)
		}
	})
	var started time.Time
	for _, job := range jobs {
		index, seen := positions[job.ID]
		if job.Running || !seen || !p.jobs[index].Running {
			continue
		}
		if started.IsZero() {
			started = c.startCue()
			if started.IsZero() {
				break
			}
			if p.exits == nil {
				p.exits = make(map[code.ProcessID]time.Time)
			}
		}
		p.exits[job.ID] = started
	}
	p.jobs = jobs
}

func processIndex(jobs []code.ProcessInfo, id string) int {
	return slices.IndexFunc(jobs, func(p code.ProcessInfo) bool { return p.ID.String() == id })
}

func (c *chats) rememberProcessReader() {
	i := &c.inspector
	p := &i.process
	key := processReadKey{session: p.session, id: p.displayed}
	reader, ok := i.processReaders[key]
	if !ok {
		return
	}
	root := i.view.Root()
	state, _ := i.ui.ScrollState(root.ID)
	reader.y = root.ScrollY
	reader.following = atProcessEnd(root) || p.catchTarget != 0 && state.Velocity.Y >= 0
	if p.align > 0 && !state.Active && root.ScrollY == p.alignedY {
		reader.y, reader.following = p.alignY, p.alignEnd
	}
	reader.unread = i.newOutput.Get()
	i.processReaders[key] = reader
	if state.Active {
		_ = i.ui.ScrollTo(root.ID, root.ScrollX, root.ScrollY)
	}
}

func (c *chats) syncProcessDetail(key detailKey) {
	i := &c.inspector
	s := &c.items[c.current]
	key.status, key.body = "processes", "No managed processes in this session."
	var reader processReader
	var unread, running bool
	index := processIndex(i.process.jobs, s.processID)
	if s.processID == "" && len(i.process.jobs) > 0 {
		index = 0
	}
	if index != i.processList.Selected() {
		i.processList.Select(index)
	}
	if index >= 0 {
		p := i.process.jobs[index]
		running = p.Running
		s.processID = p.ID.String()
		if s.processID != i.process.displayed {
			c.rememberProcessReader()
		}
		readKey := processReadKey{session: c.current, id: s.processID}
		reader = i.processReaders[readKey]
		output, status, more := reader.tail.Read(&s.thread, s.processID)
		unread = reader.unread || reader.output != output
		stored := reader
		stored.seen, stored.output = true, output
		i.processReaders[readKey] = stored
		i.poll = more || i.poll
		i.next = time.Now().Add(250 * time.Millisecond)
		key.process = s.processID
		key.status = fmt.Sprintf("PID %d  ·  %s", p.PID, status)
		key.body = "$ " + processTitle(p) + "\n\n" + output
	} else if s.processID != "" {
		key.body = "This process is no longer managed by this session."
	}
	c.syncProcessLinks(key.process)
	c.syncProcessControl(key.process, running)
	root := i.view.Root()
	previous := i.cache
	changed := previous.tab != key.tab || previous.session != key.session || i.process.displayed != key.process
	if !changed && previous == key {
		return
	}
	i.heading.Set(key.status)
	i.cache = key
	newOutput := !changed && previous.body != key.body
	if !changed && !newOutput && previous.columns == key.columns {
		return // An exit alone changes the status, not the log or its scroll.
	}

	state, _ := i.ui.ScrollState(root.ID)
	following := c.mark.owner != root.ID && atProcessEnd(root) && !state.Active
	rows := detailRows{columns: key.columns}
	rows.plain(key.body)
	if c.mark.owner == root.ID {
		start, end := c.mark.bounds()
		if changed || end.row >= len(rows.rows) || !slices.EqualFunc(i.rows[start.row:end.row+1], rows.rows[start.row:end.row+1], func(a, b line) bool {
			return a.text == b.text && a.soft == b.soft
		}) {
			c.mark.clear()
		}
	}
	i.rows = rows.rows
	i.view.SetCount(len(i.rows))
	switch {
	case changed:
		i.process.displayed = key.process
		i.process.catchTarget = 0
		follow := !reader.seen || reader.following
		i.newOutput.Set(!follow && unread)
		// The command list and context buttons can change the viewport height
		// on the first layout; settle the saved offset against that layout too.
		i.process.alignEnd, i.process.alignY = follow, reader.y
		c.alignProcessReader()
		i.process.align, i.process.alignedY = 2, root.ScrollY
	case following:
		c.scrollProcessEnd(newOutput)
	case newOutput && i.process.catchTarget == 0 && !atProcessEnd(root):
		i.newOutput.Set(true)
	}
}

func atProcessEnd(root *f.Widget) bool {
	return root.ScrollY >= processEnd(root)-0.5
}

func processEnd(root *f.Widget) float64 {
	return max(0, root.ContentHeight-root.Bounds.H)
}

func (c *chats) alignProcessReader() {
	i := &c.inspector
	root := i.view.Root()
	y := processEnd(root)
	if !i.process.alignEnd {
		y = min(y, i.process.alignY)
	}
	_ = i.ui.ScrollTo(root.ID, root.ScrollX, y)
}

func (c *chats) scrollProcessEnd(smooth bool) {
	i := &c.inspector
	root := i.view.Root()
	i.process.catchTarget = 0
	end := processEnd(root)
	if smooth && !i.ui.ReducedMotion && !atProcessEnd(root) && end-root.ScrollY <= root.Bounds.H &&
		i.ui.ScrollToSmooth(root.ID, root.ScrollX, end) == nil {
		i.process.catchTarget = end
		return
	}
	_ = i.ui.ScrollTo(root.ID, root.ScrollX, end)
}

func (c *chats) catchUpProcess() {
	i := &c.inspector
	if c.mark.owner == i.view.Root().ID {
		c.mark.clear()
	}
	i.process.align = 0
	c.scrollProcessEnd(true)
}

// Remember arrival from the scroll event itself, including when the reader
// scrolls away again before the next application update.
func (c *chats) processScrolled(f.ScrollOffset) {
	i := &c.inspector
	root := i.view.Root()
	if i.process.active && root.ScrollY >= processEnd(root) {
		i.process.catchTarget = 0
		i.newOutput.Set(false)
	}
}

// tickProcessView settles presentation only. Process polling and reads remain
// on the inspector's existing refresh path; the toolkit owns smooth-scroll frames.
func (c *chats) tickProcessView() bool {
	i := &c.inspector
	p := &i.process
	if !p.active {
		return false
	}
	if len(p.exits) != 0 {
		now := time.Now()
		for id, started := range p.exits {
			if now.Sub(started) >= cueDuration || i.ui.ReducedMotion {
				delete(p.exits, id)
			}
		}
	}
	root := i.view.Root()
	state, _ := i.ui.ScrollState(root.ID)
	redraw := false
	if p.align > 0 {
		end := processEnd(root)
		if state.Active || root.ScrollY < min(p.alignedY, end)-0.5 || root.ScrollY > min(p.alignedY, end)+0.5 || c.mark.owner == root.ID {
			p.align = 0
		} else {
			p.align--
			c.alignProcessReader()
			redraw = p.align > 0 || root.ScrollY != p.alignedY
			p.alignedY = root.ScrollY
		}
	}
	if target := p.catchTarget; target != 0 {
		selecting := c.mark.owner == root.ID
		switch {
		case selecting || state.Velocity.Y < 0:
			if selecting && state.Active {
				_ = i.ui.ScrollTo(root.ID, root.ScrollX, root.ScrollY)
			}
			p.catchTarget = 0
			i.newOutput.Set(!atProcessEnd(root))
			redraw = true
		case !state.Active:
			p.catchTarget = 0
			if !atProcessEnd(root) {
				// Don't retarget an active spring on a poll: a wheel or touch
				// gesture may have interrupted it without a frame of motion yet.
				if root.ScrollY >= min(target, processEnd(root))-0.5 {
					c.scrollProcessEnd(true)
				} else {
					i.newOutput.Set(true)
				}
				redraw = true
			}
		}
	}
	if i.newOutput.Get() && atProcessEnd(root) {
		i.newOutput.Set(false)
		redraw = true
	}
	return redraw
}
