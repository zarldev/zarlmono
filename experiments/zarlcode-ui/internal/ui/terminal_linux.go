//go:build linux && cgo && ghostty

package ui

import (
	"context"
	"image/color"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/terminal"
)

type conversationTerminal struct {
	pane       *terminal.Pane
	view       *f.Terminal
	state      string
	cols, rows int
}

// Each conversation retains its own PTY and ANSI display, including while hidden.
// The dock and its callbacks run on the UI thread.
type terminalDock struct {
	ui         *f.UI
	sessions   map[int]conversationTerminal
	index      int
	generation uint64
	open       *f.Property[bool]
	enabled    *f.Property[bool]
	state      *f.Property[string]
	next       time.Time
}

func terminalScreenID(index int) string {
	if index == 0 {
		return "terminal-screen"
	}
	return "terminal-screen-" + strconv.Itoa(index)
}

func (c *chats) terminalButton(u *f.UI) f.Element {
	d := &c.terminal
	d.ui = u
	d.sessions = make(map[int]conversationTerminal)
	d.index = c.current
	d.open = f.NewProperty(false)
	d.enabled = f.NewProperty(!c.currentLaunch().ReadOnly)
	d.state = f.NewProperty(d.currentState())
	return f.Button("Terminal").ID("terminal").Small().Variant(f.Ghost).Description("Conversation terminal · Ctrl+T").BindEnabled(d.enabled).OnClick(func() {
		c.openTerminal(u)
	}).FontSize(metaSize).Padding(spaceXS, 2).Grow(8).Basis(f.Px(0)).MinWidth(f.Px(0))
}

func (c *chats) switchTerminal() {
	d := &c.terminal
	if old := d.sessions[d.index]; old.view != nil {
		old.view.Root().Hidden = true
		// Replacing the initial empty conversation can reuse its index. It
		// cannot have a live shell, and must not inherit an exited display.
		if d.index == c.current && old.pane == nil {
			if err := d.remove(d.index); err != nil {
				d.state.Set("terminal display: " + err.Error())
				return
			}
		}
	}
	d.index = c.current
	d.generation++
	d.enabled.Set(!c.currentLaunch().ReadOnly)
	if current := d.sessions[d.index]; current.view != nil {
		current.view.Root().Hidden = !d.enabled.Get()
	}
	d.state.Set(d.currentState())
}

func (c *chats) terminalInUse(index int) bool { return c.terminal.sessions[index].pane != nil }

func (d *terminalDock) currentState() string {
	if !d.enabled.Get() {
		return "terminal disabled for read-only sessions"
	}
	if state := d.sessions[d.index].state; state != "" {
		return state
	}
	return "no shell"
}

func (c *chats) openTerminal(u *f.UI) {
	launch := c.currentLaunch()
	if launch.ReadOnly {
		return
	}
	d := &c.terminal
	index, generation := c.current, d.generation
	c.inspectTab(InspectorTabs.TERMINALVIEW)
	if !c.terminalInUse(index) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		sb, err := launch.TerminalSandbox(ctx)
		if err != nil {
			d.state.Set("terminal unavailable · check shell sandbox settings")
			return
		}
		pane, err := terminal.Open(launch.Root, 80, 14, sb)
		if err != nil {
			d.state.Set("terminal unavailable: " + err.Error())
			return
		}
		if err := d.remove(index); err != nil {
			pane.Close()
			d.state.Set("terminal display: " + err.Error())
			return
		}
		view, err := c.mountTerminal(u, index)
		if err != nil {
			pane.Close()
			d.state.Set("terminal display: " + err.Error())
			return
		}
		state := filepath.Base(terminal.ConfiguredShell()) + " · sandbox off"
		if sb != nil {
			state = filepath.Base(terminal.ConfiguredShell()) + " · sandbox on"
		}
		d.sessions[index] = conversationTerminal{pane: pane, view: view, state: state}
		d.state.Set(state)
	}
	shell := d.sessions[index].pane
	u.Post(func() {
		if c.current == index && d.generation == generation && d.sessions[index].pane == shell {
			u.FocusWidget(terminalScreenID(index))
		}
	})
}

func (d *terminalDock) remove(index int) error {
	if entry := d.sessions[index]; entry.view != nil {
		if err := d.ui.RemoveTree(entry.view.Root().ID); err != nil {
			return err
		}
		delete(d.sessions, index)
	}
	return nil
}

func (d *terminalDock) active() bool {
	for _, entry := range d.sessions {
		if entry.pane != nil {
			return true
		}
	}
	return false
}

func (d *terminalDock) close() {
	for _, entry := range d.sessions {
		if entry.pane != nil {
			entry.pane.Close()
		}
	}
	clear(d.sessions)
}

func (d *terminalDock) setState(index int, state string) {
	entry := d.sessions[index]
	entry.state = state
	d.sessions[index] = entry
	if index == d.index && d.enabled.Get() {
		d.state.Set(state)
	}
}

func (d *terminalDock) resize(index, cols, rows int) {
	if pane := d.sessions[index].pane; pane != nil {
		if err := pane.Resize(uint16(cols), uint16(rows)); err != nil {
			d.setState(index, "resize failed: "+err.Error())
		}
	}
}

func (d *terminalDock) poll(u *f.UI) bool {
	if time.Now().Before(d.next) || !d.active() {
		return false
	}
	d.next = time.Now().Add(33 * time.Millisecond)
	visibleChanged := false
	for index, entry := range d.sessions {
		if entry.pane == nil {
			continue
		}
		visible := index == d.index && d.open.Get() && d.enabled.Get()
		if visible {
			// PTY cells are laid out before the window zoom is applied.
			if b := entry.view.Root().Bounds; b.W > 100 && b.H > 60 {
				cols := min(300, max(12, int(b.W/f.TerminalCellWidth(13))))
				rows := min(60, max(2, int(b.H/21)))
				if cols != entry.cols || rows != entry.rows {
					entry.cols, entry.rows = cols, rows
					d.sessions[index] = entry
					if err := entry.view.Resize(cols, rows); err != nil {
						d.setState(index, "display resize failed: "+err.Error())
					} else {
						d.resize(index, cols, rows)
					}
				}
			}
		}
		data, changed, ended := entry.pane.Poll()
		if changed {
			if _, err := entry.view.Write([]byte(data)); err != nil {
				d.setState(index, "terminal display failed: "+err.Error())
			}
		}
		if ended {
			entry.pane.Close()
			entry = d.sessions[index]
			entry.pane = nil
			d.sessions[index] = entry
			d.setState(index, "shell exited")
		}
		visibleChanged = visibleChanged || (visible && (changed || ended))
	}
	return visibleChanged
}

func (d *terminalDock) write(index int, text string) {
	if pane := d.sessions[index].pane; pane != nil {
		if err := pane.Send(text); err != nil {
			d.setState(index, "terminal input: "+err.Error())
		}
	}
}

// Committed multiline input is a paste, not multiple shell submissions.
func (d *terminalDock) input(index int, text string) {
	if len(text) > 1 && strings.ContainsAny(text, "\r\n\x00") {
		text = strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == 0 {
				return ' '
			}
			return r
		}, text)
	}
	d.write(index, text)
}

func (c *chats) terminalKey(u *f.UI, key f.Key, mods f.Modifiers) bool {
	if key == f.KeyT && (mods.Control || mods.Meta) {
		c.openTerminal(u)
		return true
	}
	return false
}

func (d *terminalDock) show(on bool) { d.open.Set(on) }

func (c *chats) terminalPane(*f.UI) f.Element {
	d := &c.terminal
	return f.FlexColumn(label("", steel).ID("terminal-state").BindText(d.state).NoShrink()).
		ID("terminal-pane").Gap(8).Grow(1).Basis(f.Px(0)).BindVisible(d.open)
}

func (c *chats) mountTerminal(u *f.UI, index int) (*f.Terminal, error) {
	d := &c.terminal
	id := terminalScreenID(index)
	var view *f.Terminal
	owns := func() bool { return view != nil && d.sessions[index].view == view }
	canInput := func() bool {
		return owns() && c.current == index && d.open.Get() && d.enabled.Get()
	}
	palette := f.TerminalDarkTheme()
	palette.Background, palette.Foreground, palette.Cursor = carbon, ink, focus
	palette.ANSI = [16]color.NRGBA{carbon, salmon, sage, amber, steel, mauve, muted, ink, guide, salmon, sage, amber, steel, mauve, muted, ink}
	screen := f.NewTerminal(f.TerminalOptions{
		Columns: 80, Rows: 14, Scrollback: 256, FontSize: 13, Theme: &palette,
		OnInput: func(text string) {
			if canInput() {
				d.input(index, text)
			}
		},
		// Protocol replies and PTY resize sequences belong to this display,
		// even while another conversation is selected.
		OnResponse: func(text string) {
			if owns() {
				d.write(index, text)
			}
		},
		OnResize: func(cols, rows int) {
			if owns() {
				d.resize(index, cols, rows)
			}
		},
	}).ID(id).Into(&view).Grow(1).Basis(f.Px(0))
	keyInput := screen.Widget.OnKey
	screen.Widget.OnKey = func(key f.Key, mods f.Modifiers) bool {
		if !canInput() {
			return false
		}
		if (mods.Control || mods.Meta) && key == f.KeyComma {
			return c.settingsKey(u, key, mods)
		}
		if c.terminalKey(u, key, mods) {
			return true
		}
		if mods.Control && mods.Shift {
			switch key {
			case f.KeyC:
				view.CopySelection()
				return true
			case f.KeyV:
				shell, generation := d.sessions[index].pane, d.generation
				if shell != nil {
					u.ReadClipboardText(func(text string, err error) {
						if !canInput() || d.generation != generation || d.sessions[index].pane != shell || u.Focused() != id {
							return
						}
						if err != nil {
							d.setState(index, "clipboard unavailable")
							return
						}
						text = strings.Map(func(r rune) rune {
							if r < 32 || r == 127 {
								return ' '
							}
							return r
						}, text)
						if err := view.SendPaste(text); err != nil {
							d.setState(index, "paste unavailable")
						}
					})
				}
				return true
			}
		}
		return keyInput(key, mods)
	}
	if err := u.AddChildTree("terminal-pane", screen); err != nil {
		return nil, err
	}
	return view, nil
}
