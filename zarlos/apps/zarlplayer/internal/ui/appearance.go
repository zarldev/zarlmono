package ui

import (
	"context"
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zkit/tui/appearance"
)

func (m *model) startThemePicker() {
	if m.appearanceStore == nil {
		m.status = "appearance store unavailable"
		return
	}
	p, err := appearance.NewPicker(m.ctx, m.appearanceStore, "zarlplayer", m.options.Workspace, m.palette)
	if err != nil {
		m.status = fmt.Sprintf("appearance: %v", err)
		return
	}
	if m.options.Theme != "" {
		p.SetEffective(appearance.Choice{Name: m.palette.Name, Scope: "session", Theme: m.palette})
	}
	m.appearanceChecked = time.Now()
	m.themeStatusBefore = m.status
	m.themePicker = p
	m.themeBefore = m.palette
	m.overlay = themeOverlayName
}
func (m *model) themeKey(key string) {
	p := m.themePicker
	if p == nil {
		m.overlay = ""
		return
	}
	switch key {
	case "up", "k":
		p.Move(-1)
		m.palette = p.Preview()
	case "down", "j":
		p.Move(1)
		m.palette = p.Preview()
	case tabKey:
		p.CycleScope()
	case "enter", "r":
		var choice appearance.Choice
		var err error
		if key == "r" {
			choice, err = p.Inherit(m.ctx)
		} else {
			choice, err = p.Commit(m.ctx)
		}
		if err != nil {
			m.status = fmt.Sprintf("appearance: %v", err)
			return
		}
		m.options.Theme = "" // An explicit scoped choice resumes family inheritance.
		m.palette = choice.Theme
		m.appearanceChoice = choice
		m.status = fmt.Sprintf("theme · %s (%s)", choice.Name, choice.Scope)
		m.appearanceChecked = time.Now()
		m.themePicker = nil
		m.overlay = ""
	case "esc":
		m.palette = m.themeBefore
		m.appearanceChecked = time.Now()
		m.themePicker = nil
		m.overlay = ""
		m.status = m.themeStatusBefore
	}
}
func (m *model) drawThemePicker(b uv.Screen) {
	if m.themePicker == nil {
		return
	}
	top := max(0, m.height-min(m.height-2, 14)-2)
	h := max(0, m.height-2-top)
	for i, line := range m.themePicker.LinesWithStyle(m.width, h, m.chrome()) {
		m.chromeLine(b, 0, top+i, m.width, line)
	}
}
func (m *model) selectionLine(b uv.Screen, x, y, w int, text string) {
	if w <= 0 {
		return
	}
	m.chromeLine(b, x, y, w, m.chrome().Selection(tableText(text), w, true))
}

type appearanceResolved struct {
	choice  appearance.Choice
	err     error
	checked time.Time
}

// Refresh on the existing owned tick; store I/O runs in a Tea command, never Update/View.
func (m *model) appearanceRefresh() tea.Cmd {
	if m.appearanceStore == nil || m.themePicker != nil || m.options.Theme != "" || time.Since(m.appearanceChecked) < 5*time.Second {
		return nil
	}
	checked := time.Now()
	m.appearanceChecked = checked
	store, ctx, workspace := m.appearanceStore, m.ctx, m.options.Workspace
	return func() tea.Msg {
		choice, err := store.Resolve(ctx, "zarlplayer", workspace)
		return appearanceResolved{choice: choice, err: err, checked: checked}
	}
}
func (m *model) receiveAppearance(v appearanceResolved) {
	if m.themePicker != nil || m.options.Theme != "" || v.checked != m.appearanceChecked {
		return
	}
	if v.err != nil {
		m.status = fmt.Sprintf("appearance: %v", v.err)
		return
	}
	if v.choice.Name != m.appearanceChoice.Name || v.choice.Scope != m.appearanceChoice.Scope {
		m.appearanceChoice = v.choice
		m.palette = v.choice.Theme
		m.status = fmt.Sprintf("theme · %s (%s)", v.choice.Name, v.choice.Scope)
	}
}
func resolveAppearance(ctx context.Context, options Options) (*appearance.Store, appearance.Choice, string) {
	path, err := appearance.DefaultPath()
	if err != nil {
		return nil, appearance.Choice{}, err.Error()
	}
	store := appearance.New(path)
	choice, err := store.Resolve(ctx, "zarlplayer", options.Workspace)
	if err != nil {
		return store, choice, err.Error()
	}
	return store, choice, ""
}
func currentWorkspace() string { cwd, _ := os.Getwd(); return cwd }
