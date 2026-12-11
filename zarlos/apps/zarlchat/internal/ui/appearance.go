package ui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zkit/tui/appearance"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

func (m *Model) applyPalette(p theme.Theme) {
	if m.style.Plain {
		p = theme.Theme{Name: p.Name}
	}
	m.palette, m.style.Theme = p, p
}

func (m *Model) openPicker() {
	if m.picker != nil {
		return
	}
	store := m.appearance
	if store == nil { // Directly constructed offline models may use the family config path too.
		path, err := appearance.DefaultPath()
		if err != nil {
			m.status, m.statusError = "appearance: "+err.Error(), true
			return
		}
		store = appearance.New(path)
	}
	picker, err := appearance.NewPicker(m.ctx, store, "zarlchat", m.options.Workspace, m.palette)
	if err != nil {
		m.status, m.statusError = "appearance: "+err.Error(), true
		return
	}
	if m.options.Theme != "" {
		picker.SetEffective(appearance.Choice{Name: m.palette.Name, Scope: "session", Theme: m.palette})
	}
	m.pickerOrigin, m.pickerStatus, m.pickerStatusError = m.palette, m.status, m.statusError
	m.picker = picker
	m.appearanceGeneration++
}

func (m *Model) pickerKey(key string) {
	switch key {
	case "up", "k":
		m.picker.Move(-1)
		m.applyPalette(m.picker.Preview())
	case "down", "j":
		m.picker.Move(1)
		m.applyPalette(m.picker.Preview())
	case keyTab:
		m.picker.CycleScope()
	case keyEscape:
		m.applyPalette(m.pickerOrigin)
		m.status, m.statusError = m.pickerStatus, m.pickerStatusError
		m.picker = nil
	case keyEnter, "r":
		var choice appearance.Choice
		var err error
		if key == keyEnter {
			choice, err = m.picker.Commit(m.ctx)
		} else {
			choice, err = m.picker.Inherit(m.ctx)
		}
		if err != nil {
			m.status, m.statusError = "appearance: "+err.Error(), true
			return
		}
		m.picker = nil
		m.appearanceScope = choice.Scope
		m.options.Theme = "" // A committed/reset scoped choice resumes inheritance.
		m.applyPalette(choice.Theme)
		m.status, m.statusError = "theme · "+choice.Name+" ("+choice.Scope+")", false
	}
}

func (m *Model) appearanceRefresh() tea.Cmd {
	if m.options.Theme != "" || m.picker != nil || m.appearance == nil {
		return nil
	}
	m.appearanceGeneration++
	generation, store, workspace, ctx := m.appearanceGeneration, m.appearance, m.options.Workspace, m.ctx
	return func() tea.Msg {
		choice, err := store.Resolve(ctx, "zarlchat", workspace)
		return appearanceResult{generation, choice, err}
	}
}
