package ui

// selection gives keyboard focus a stronger surface while retaining a subdued
// selected-item marker in the other pane. Avatar identity colors stay separate.
func (m *Model) selection(text string, width int, selected, focused bool) string {
	style := m.style
	if focused {
		style.Theme.Selection = m.palette.Primary
		style.Theme.Fg = m.palette.Bg
	}
	return style.Selection(text, width, selected)
}
