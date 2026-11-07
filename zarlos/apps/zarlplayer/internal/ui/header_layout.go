package ui

// normalBothAudioStart reserves the artwork's existing columns, the metadata
// column, and a two-cell gap before the two horizontal audio panes. On narrow
// screens metadata takes priority over an unusably small audio pane.
func normalBothAudioStart(width, metadataX int) int {
	if width <= metadataX || width-metadataX < 34 {
		return width
	}
	metadataWidth := max(20, width/4)
	metadataWidth = min(metadataWidth, width-metadataX-14) // gap + 12 audio cells
	return metadataX + metadataWidth + 2
}

// normalAudioLayout keeps the native artwork geometry. When metadata and a
// readable lyrics pane cannot coexist, the audio pane owns the remaining width.
func (m *model) normalAudioLayout() (int, int, bool) {
	ax, _, aw, _ := m.artRect()
	metadataX := max(0, ax+aw+2)
	audioX := m.width
	if (m.playback.Playing && m.lyrics.mode != AudioModes.NONE || m.lyrics.wantsLyrics()) && m.width-metadataX > 26 {
		audioX = max(metadataX+26, m.width-m.width*45/100)
		if m.lyrics.mode == AudioModes.BOTH && !m.lyrics.serviceUnavailable() {
			audioX = normalBothAudioStart(m.width, metadataX)
		}
	}
	if m.lyrics.wantsLyrics() && m.width-metadataX >= 18 && (audioX >= m.width || m.width-audioX < 18) {
		return metadataX, metadataX, true
	}
	return metadataX, audioX, false
}

// normalAudioRect is shared by rendering and lyric hit testing. Compact lyrics
// keeps track/artist context above its text without adding rows to the header.
func (m *model) normalAudioRect() (int, int, int, int) {
	_, y, _, _ := m.artRect()
	_, x, compact := m.normalAudioLayout()
	width, rows := max(0, m.width-x), m.headerMediaRows()
	if compact {
		contextRows := min(2, max(0, rows-2))
		y += contextRows
		rows -= contextRows
	}
	return x, y, width, rows
}
