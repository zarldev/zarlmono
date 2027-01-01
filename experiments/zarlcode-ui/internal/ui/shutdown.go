package ui

import (
	"strings"
	"sync"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
)

type shutdownIntent uint8

const (
	closeWindow shutdownIntent = iota + 1
	quitApp
)

func (i shutdownIntent) verb() string {
	if i == quitApp {
		return "quit"
	}
	return "close"
}

// ShutdownGate bridges native close/quit callbacks and the single desktop
// view. A native request is vetoed until the view has checked its live state.
// An approval allows exactly one retry of the same native action.
type ShutdownGate struct {
	mu sync.Mutex
	// The binding exists only while the session view is alive.
	view   *window.View
	check  func(shutdownIntent)
	intent shutdownIntent
	allow  bool

	closeWindow, quitApp, reveal func()
}

// NewShutdownGate creates a gate whose callbacks retry the corresponding
// native operation or reveal a window that needs a decision. They run on
// the render thread; the host owns dispatch to its native main thread.
func NewShutdownGate(closeWindow, quitApp, reveal func()) *ShutdownGate {
	return &ShutdownGate{closeWindow: closeWindow, quitApp: quitApp, reveal: reveal}
}

// ShouldClose reports whether the native window close hook may proceed.
func (g *ShutdownGate) ShouldClose() bool { return g.request(closeWindow) }

// ShouldQuit reports whether a native application quit request may proceed.
func (g *ShutdownGate) ShouldQuit() bool { return g.request(quitApp) }

func (g *ShutdownGate) request(intent shutdownIntent) bool {
	g.mu.Lock()
	if g.view == nil {
		g.mu.Unlock()
		return true
	}
	if g.intent != 0 {
		allow := g.intent == intent && g.allow
		if allow {
			g.allow = false
		}
		g.mu.Unlock()
		return allow
	}
	g.intent = intent
	v, check := g.view, g.check
	g.mu.Unlock()

	// Native hooks may be off the render thread, or already on it. Never
	// wait for Flush here: on some hosts that would wait for ourselves.
	if v.UI.Post(func() { check(intent) }) {
		v.Invalidate()
	}
	return false
}

const shutdownDialogID = "shutdown-dialog"

type shutdownState struct {
	gate           *ShutdownGate
	request        shutdownIntent
	actionable     *f.Property[bool]
	detail, action *f.Property[string]
	reviewed       string
	closing        bool
}

func (c *chats) bindShutdown(v *window.View, gate *ShutdownGate) {
	c.shutdownState.gate = gate
	gate.mu.Lock()
	gate.view = v
	gate.check = func(intent shutdownIntent) {
		if c.shutdownState.gate == gate {
			c.reviewShutdown(v.UI, intent)
		}
	}
	gate.mu.Unlock()
}

func (c *chats) detachShutdown() {
	s := &c.shutdownState
	if g := s.gate; g != nil {
		g.mu.Lock()
		g.view, g.check, g.intent, g.allow = nil, nil, 0, false
		g.mu.Unlock()
		s.gate, s.request = nil, 0
	}
}

func (c *chats) shutdownPending() bool { return c.shutdownState.request != 0 }

func (c *chats) shutdownDialog(u *f.UI) f.Element {
	s := &c.shutdownState
	s.actionable = f.NewProperty(true)
	s.detail, s.action = f.NewProperty(""), f.NewProperty("")
	return f.AlertDialog(f.FlexRow(
		f.Button("Cancel").ID("shutdown-cancel").Variant(f.Outline).BindEnabled(s.actionable).CloseTarget(shutdownDialogID),
		f.Button("").ID("shutdown-confirm").Variant(f.Destructive).BindText(s.action).BindEnabled(s.actionable).OnClick(func() {
			if s.request != 0 && !s.closing {
				detail, action := c.shutdownWarning(s.request)
				if detail != "" && detail != s.reviewed {
					s.reviewed = detail
					s.detail.Set(detail)
					s.action.Set(action)
					u.FocusWidget("shutdown-cancel")
					return
				}
				c.finishShutdown(u)
			}
		}),
	).Gap(spaceSM)).ID(shutdownDialogID).Title("Exit zarlcode").CancelID("shutdown-cancel").
		BindDescription(s.detail).OnOpenChange(func(open bool) {
		if open || s.request == 0 {
			return
		}
		if s.closing {
			// The toolkit has already removed the dialog from the stack;
			// keep the workbench inert until the native retry finishes.
			_ = u.OpenOverlay(shutdownDialogID)
			return
		}
		s.gate.mu.Lock()
		s.gate.intent = 0
		s.gate.mu.Unlock()
		s.request = 0
	})
}

func (c *chats) reviewShutdown(u *f.UI, intent shutdownIntent) {
	s := &c.shutdownState
	s.request = intent
	detail, action := c.shutdownWarning(intent)
	if detail == "" {
		c.finishShutdown(u)
		return
	}
	s.reviewed = detail
	s.detail.Set(detail)
	s.action.Set(action)
	_ = u.OpenOverlay(shutdownDialogID)
	s.gate.reveal()
}

func (c *chats) shutdownWarning(intent shutdownIntent) (string, string) {
	interrupt, lose, drafts := c.shutdownRisks()
	var detail []string
	if len(interrupt) != 0 {
		detail = append(detail, "This will interrupt "+strings.Join(interrupt, ", ")+".")
	}
	if len(lose) != 0 {
		detail = append(detail, "This will discard "+strings.Join(lose, ", ")+".")
	}
	action := "Close anyway"
	if intent == quitApp {
		action = "Quit anyway"
	}
	if drafts {
		if c.restoresDrafts() {
			detail = append(detail, "Only session text drafts are saved for private recovery.")
			action = "Save drafts and " + intent.verb()
		} else {
			detail = append(detail, "Unsent drafts not covered by private text recovery will be discarded.")
		}
	}
	return strings.Join(detail, " "), action
}

func (c *chats) finishShutdown(u *f.UI) {
	s := &c.shutdownState
	// The opt-in saver is a no-op when recovery is off. When only some
	// tabs are eligible, it still saves those tabs before native teardown.
	if err := c.saveBeforeQuit(); err != nil {
		const notice = "Private text drafts were not saved. Check storage and recovery limits. Cancel to keep working, or retry saving."
		alreadyShown := u.Visible(shutdownDialogID)
		s.detail.Set(notice)
		s.action.Set("Retry save and " + s.request.verb())
		_ = u.OpenOverlay(shutdownDialogID)
		u.FocusWidget("shutdown-cancel")
		u.Announce(notice)
		if !alreadyShown {
			s.gate.reveal()
		}
		return
	}

	s.closing = true
	s.detail.Set("Finishing shutdown.")
	s.action.Set("Closing…")
	s.actionable.Set(false)
	_ = u.OpenOverlay(shutdownDialogID)
	g := s.gate
	g.mu.Lock()
	g.allow = true
	g.mu.Unlock()
	if s.request == quitApp {
		g.quitApp()
	} else {
		g.closeWindow()
	}
}

func (c *chats) shutdownRisks() (interrupt, lose []string, drafts bool) {
	var turns, children, jobs, terminals, queue, retry, images, sessions bool
	drafts = c.draft.Get() != ""
	for _, slot := range c.open {
		s := &c.items[slot]
		turns = turns || s.thread.Busy()
		if !children {
			d := s.thread.Delegation()
			children = d.Active != 0 || d.Starting != 0
		}
		if !jobs {
			for _, process := range s.thread.Processes() {
				if process.Running {
					jobs = true
					break
				}
			}
		}
		terminals = terminals || c.terminalInUse(slot)
		queue = queue || len(s.thread.Queued()) != 0
		retry = retry || s.thread.FailedPrompt() != ""
		images = images || s.images.active()
		sessions = sessions || s.pendingName || s.nameError || s.shutdownUnsavedTranscript()
		drafts = drafts || (slot != c.current && s.draft != "")
	}
	for _, risk := range []struct {
		present bool
		label   string
	}{
		{turns, "active turns"}, {children, "child agents"}, {jobs || c.processControlBusy(), "managed jobs or job controls"},
		{terminals, "open terminals"},
		{c.startPage.result != nil || c.workspaces.pending != nil || c.modelPending() || c.settings.migration.result != nil, "pending operations"},
	} {
		if risk.present {
			interrupt = append(interrupt, risk.label)
		}
	}
	for _, risk := range []struct {
		present bool
		label   string
	}{
		{queue || c.tray.editing.Get(), "queued prompts"}, {retry, "retry state"}, {images, "unsent or loading attachments"},
		{sessions || c.rename.shown.Get(), "unsaved session changes"}, {c.settings.editor.Dirty() != 0, "unapplied settings"},
		{(c.startPage.shown.Get() && c.startPage.prompt.Get() != "") || (c.workspaces.shown.Get() && c.workspaces.draft != ""), "unsubmitted launcher or workspace text"},
	} {
		if risk.present {
			lose = append(lose, risk.label)
		}
	}
	return interrupt, lose, drafts
}

func (s *conversation) shutdownUnsavedTranscript() bool {
	n := s.thread.Len()
	if n > 0 && s.thread.SavedID() == "" && s.sourceID == "" {
		return true
	}
	// SavedID names the last successfully saved revision, not necessarily
	// the latest turn. Thread currently projects a write failure as its own
	// session notice; look only in the latest turn, never at model content.
	for i := n - 1; i >= 0; i-- {
		speaker, text := s.thread.Message(i)
		if speaker == "you" {
			break
		}
		if speaker == "session" && text == "Could not save this turn. This window still has its context." {
			return true
		}
	}
	return false
}
