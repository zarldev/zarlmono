package ui

// sidebarBottom is the exclusive picture/text edge. The selection card's rule
// occupies the preceding terminal row and must never be inside an image clip.
func (m *Model) sidebarBottom() int { return m.selectionTop() - 1 }

func (m *Model) sidebarHeight() int {
	return max(0, m.sidebarBottom()-m.contentTop())
}
