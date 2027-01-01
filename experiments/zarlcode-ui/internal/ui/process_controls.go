package ui

import (
	"errors"
	"fmt"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// Unlike processView, these controls outlive selection changes and the
// inspector hiding. The view thread owns all state except the worker result.
type processControls struct {
	open, showStop, showDraft, available *f.Property[bool]
	sessionLabel, jobLabel, feedback     *f.Property[string]
	target, noticeKey                    processReadKey
	notice                               string
	pending                              <-chan processStopResult
}

type processStopResult struct {
	exited bool
	err    error
}

func newProcessControls() processControls {
	return processControls{
		open: f.NewProperty(false), showStop: f.NewProperty(false),
		showDraft: f.NewProperty(false), available: f.NewProperty(true),
		sessionLabel: f.NewProperty(""), jobLabel: f.NewProperty(""), feedback: f.NewProperty(""),
	}
}

func (c *chats) processActions() []f.Element {
	p := &c.inspector.processControl
	return []f.Element{
		f.Button("Stop…").ID("process-stop").Small().Variant(f.Outline).BindVisible(p.showStop).BindEnabled(p.available).
			Description("Stop this managed background process after confirmation").OnClick(c.requestProcessStop),
		f.Button("Draft restart request").ID("process-restart-draft").Small().Variant(f.Outline).BindVisible(p.showDraft).
			Description("Ask the agent to propose a restart for review. This only fills the composer.").OnClick(c.draftProcessRestart),
		label("", muted).ID("process-control-status").BindText(p.feedback).MinWidth(f.Px(0)).Truncate(),
	}
}

func (c *chats) processControlDialog(u *f.UI) f.Element {
	p := &c.inspector.processControl
	return f.Dialog(
		label("", ink).ID("process-stop-session").BindText(p.sessionLabel).Truncate(),
		label("", ink).ID("process-stop-job").BindText(p.jobLabel),
		f.Text("Sends TERM. If the process does not exit within five seconds, the harness escalates to KILL."),
		f.FlexRow(space(),
			f.Button("Cancel").ID("process-stop-cancel").Variant(f.Ghost).CloseTarget("process-stop-dialog"),
			f.Button("Stop process").ID("process-stop-confirm").Variant(f.Destructive).OnClick(func() { c.confirmProcessStop(u) }),
		).Gap(spaceSM),
	).ID("process-stop-dialog").Title("Stop this background process?").BindOpen(p.open)
}

func (c *chats) syncProcessControl(id string, running bool) {
	p := &c.inspector.processControl
	key := processReadKey{session: c.current, id: id}
	p.showStop.Set(id != "" && running)
	p.showDraft.Set(id != "" && !running && !c.currentLaunch().ReadOnly)
	feedback := ""
	switch {
	case c.processControlBusy() && p.target == key:
		feedback = "Stopping…"
	case p.noticeKey == key:
		feedback = p.notice
	}
	p.feedback.Set(feedback)
}

// Refresh the selected job from the owning thread, never from a row index,
// cached PID, or another session's current selection.
func (c *chats) selectedManagedProcess() (processReadKey, code.ProcessInfo, bool) {
	s := &c.items[c.current]
	key := processReadKey{session: c.current, id: s.processID}
	if key.id == "" || !c.inspector.process.active || c.inspector.process.session != c.current {
		return key, code.ProcessInfo{}, false
	}
	jobs := s.thread.Processes()
	if index := processIndex(jobs, key.id); index >= 0 {
		return key, jobs[index], true
	}
	return key, code.ProcessInfo{}, false
}

func (c *chats) requestProcessStop() {
	p := &c.inspector.processControl
	if c.processControlBusy() {
		return
	}
	key, job, ok := c.selectedManagedProcess()
	if !ok || !job.Running {
		c.syncInspector()
		return
	}
	p.target = key
	p.sessionLabel.Set(fmt.Sprintf("Session: %q", c.items[key.session].title))
	p.jobLabel.Set(fmt.Sprintf("Managed process: %s (PID %d)", job.ID, job.PID))
	u := c.inspector.ui
	u.Blur()
	p.open.Set(true)
	u.Post(func() { u.FocusWidget("process-stop-cancel") })
}

func (c *chats) confirmProcessStop(u *f.UI) {
	p := &c.inspector.processControl
	if !p.open.Get() || c.processControlBusy() {
		return
	}
	p.open.Set(false)
	key, job, ok := c.selectedManagedProcess()
	if key != p.target || !ok || !job.Running {
		p.noticeKey, p.notice = p.target, "Stop not sent: job no longer selected or running."
		u.Announce(p.notice)
		c.syncInspector()
		return
	}
	stop, ok := c.items[key.session].thread.PrepareProcessStop(job.ID)
	if !ok {
		u.Announce("Stop not sent: this session's process manager is unavailable.")
		c.syncInspector()
		return
	}
	result := make(chan processStopResult, 1)
	p.pending = result
	p.available.Set(false)
	p.feedback.Set("Stopping…")
	go func() {
		exited, err := stop()
		result <- processStopResult{exited: exited, err: err}
	}()
}

// processControlBusy is independent of the selected tab so the window keeps
// polling when the owner is in the background, and can guard session closure.
func (c *chats) processControlBusy() bool { return c.inspector.processControl.pending != nil }

func (c *chats) pollProcessControl() bool {
	p := &c.inspector.processControl
	select {
	case result := <-p.pending:
		p.pending = nil
		p.available.Set(true)
		message := "Process has exited."
		switch {
		case errors.Is(result.err, code.ErrProcessNotFound):
			message = "Process is no longer managed."
		case result.err != nil:
			message = "Stop request failed."
		case !result.exited:
			message = "Process has not exited."
		}
		p.noticeKey, p.notice = p.target, message
		if p.target.session == c.current {
			c.syncInspector()
		} else {
			s := &c.items[p.target.session]
			s.countJobs(s.thread.Processes())
		}
		if c.startPage.shown.Get() {
			c.refreshPicker()
		}
		c.inspector.ui.Announce(fmt.Sprintf("Managed process %s: %s", p.target.id, message))
		return true
	default:
		return false
	}
}

func (c *chats) closeProcessControl() {
	p := &c.inspector.processControl
	if p.pending != nil {
		// KillProcess is non-cancellable and the harness bounds the wait.
		<-p.pending
		p.pending = nil
	}
}

func (c *chats) draftProcessRestart() {
	key, job, ok := c.selectedManagedProcess()
	if !ok || job.Running || c.currentLaunch().ReadOnly {
		c.syncInspector()
		return
	}
	u := c.inspector.ui
	if c.draft.Get() != "" {
		p := &c.inspector.processControl
		p.noticeKey, p.notice = key, "Composer already has a draft."
		p.feedback.Set(p.notice)
		u.Announce("Keep or clear your existing draft before drafting a restart request.")
		return
	}
	// Refer only to the opaque managed ID. Never replay or copy the command,
	// environment, cwd, or a redacted display string as executable input.
	c.appendDraft(fmt.Sprintf("Please propose a restart of the background job with managed ID %q from this session. Verify the original launch and show the proposed command and working directory for review without exposing secrets. If you cannot verify the launch, ask me for details instead of guessing. Do not run anything until I explicitly approve the proposed launch; then use the normal tool approval and confinement rules.", job.ID))
	u.Announce("Restart request drafted. Review it before sending.")
}
