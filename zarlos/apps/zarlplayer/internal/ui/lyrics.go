package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"

	tea "charm.land/bubbletea/v2"
)

type lyricsState struct {
	mode           AudioMode
	loader         *lyricsLoader
	uri, account   string
	gen            uint64
	consentPending bool
	consent        lyricsConsentState
	pendingUpdated <-chan struct{} // demo's closed resource flight may leave TRACK pending
	document       music.Lyrics
	status         string
	scroll         int
	manual         bool  // pause synchronized follow until explicitly resumed
	delayMS        int64 // Presentation only; never changes playback or lyric timestamps.
	delays         map[lyricsDelayKey]int64
	delayOrder     []lyricsDelayKey // oldest first, bounded to 64 identities
	pending        map[lyricsDelayKey]uint64
	serial         uint64
	flashUntil     time.Time
	previousStatus string
	flashStatus    string
	httpStatus     int // latest lyric HTTP status for the current track; never replaces cached text
}

func (m *model) toggleLyrics() {
	switch m.lyrics.mode {
	case AudioModes.SPECTRUM:
		m.lyrics.mode = AudioModes.LYRICS
	case AudioModes.LYRICS:
		m.lyrics.mode = AudioModes.BOTH
	case AudioModes.BOTH:
		m.lyrics.mode = AudioModes.NONE
	default:
		m.lyrics.mode = AudioModes.SPECTRUM
	}
	if !m.lyrics.wantsLyrics() && m.lyrics.loader != nil {
		m.lyrics.loader.cancelActive()
		if m.lyrics.status == loadingLyricsMessage || m.lyrics.status == "LRCLIB enabled; loading lyrics…" {
			m.lyrics.status = ""
		}
	}
}

func (s lyricsState) wantsLyrics() bool {
	return s.mode == AudioModes.LYRICS || s.mode == AudioModes.BOTH
}

func (s lyricsState) serviceUnavailable() bool { return s.httpStatus == 503 }
func (m *model) lyricsTick(now time.Time) {
	s := &m.lyrics
	if !s.flashUntil.IsZero() && !now.Before(s.flashUntil) {
		if m.status == s.flashStatus {
			m.status = s.previousStatus
		}
		s.flashUntil = time.Time{}
		s.flashStatus = ""
	}
	if s.loader != nil {
		select {
		case r := <-s.loader.results:
			m.acceptLyricsResult(r)
		default:
		}
	}
	// The offline demo fixture explicitly has unavailable lyrics. Its service
	// resource flight can close while TRACK still projects Pending (the demo
	// engine has no native lyrics method). Do not strand that completed flight.
	if m.options.Demo && s.status == loadingLyricsMessage && s.pendingUpdated != nil {
		select {
		case <-s.pendingUpdated:
			s.status = noLyricsMessage
			s.pendingUpdated = nil
		default:
		}
	}
	uri, account := m.playback.Track.URI, m.playback.Account
	if !m.playback.Ready || !validLyricsURI(uri) {
		if s.loader != nil {
			s.loader.cancelActive()
		}
		s.uri, s.account = "", ""
		s.delayMS = 0
		s.document = music.Lyrics{}
		s.scroll, s.manual = 0, false
		s.status = ""
		s.httpStatus = 0
		return
	}
	if uri != s.uri || account != s.account {
		if s.loader != nil {
			s.loader.cancelActive()
		}
		s.uri, s.account = uri, account
		s.delayMS = 0
		s.gen++
		s.status = ""
		s.httpStatus = 0
		s.pendingUpdated = nil
		s.document = music.Lyrics{}
		s.scroll, s.manual = 0, false
	}
	if !s.wantsLyrics() || s.status != "" || s.loader == nil {
		return
	}
	s.gen++
	s.status = loadingLyricsMessage
	s.loader.submit(lyricsRequest{uri: uri, account: account, gen: s.gen})
}

// acceptLyricsResult applies only the current, visible track's completed load.
func (m *model) acceptLyricsResult(r lyricsResult) {
	s := &m.lyrics
	if !s.wantsLyrics() || r.gen != s.gen || r.uri != s.uri || r.account != s.account || !m.playback.Ready || m.playback.Track.URI != r.uri || m.playback.Account != r.account {
		return
	}
	previous := s.document
	s.document = r.document
	if s.document.Source == "" {
		s.document.Source = r.source
	}
	id := lyricsDelayKey{r.account, r.uri, s.document.Source}
	if s.pending[id] == 0 {
		s.rememberDelay(id, 0)
		if s.document.OffsetSet {
			s.rememberDelay(id, s.document.OffsetMS)
		}
	}
	s.delayMS = s.lookupDelay(id)
	usable := len(r.document.Lines) > 0 || r.document.Instrumental
	if previous.Source != s.document.Source || !sameLyricsLines(previous.Lines, s.document.Lines) || previous.Synced != s.document.Synced {
		s.scroll, s.manual = 0, false
	}
	s.httpStatus = 0
	if r.problem != nil {
		s.httpStatus = r.problem.HTTPStatus
		if r.problem.HTTPStatus != 0 && m.requestStatus.HTTPStatus == 0 {
			m.requestStatus = requestStatusFromProblem(r.problem, "lyrics")
		}
	}
	var httpErr interface{ HTTPStatusCode() int }
	if errors.As(r.err, &httpErr) {
		s.httpStatus = httpErr.HTTPStatusCode()
	}
	// Retain a previous cached document and delay when a 503 result has
	// no document. Presentation still uses only the real PCM spectrum.
	if s.httpStatus == 503 && len(r.document.Lines) == 0 && !r.document.Instrumental && len(previous.Lines) > 0 {
		s.document = previous
		s.delayMS = s.lookupDelay(lyricsDelayKey{r.account, r.uri, previous.Source})
	}
	switch {
	case r.err != nil:
		s.status = lyricsErrorLabel(r.err)
	case usable && r.state != music.Unavailable:
		s.status = readyState
	case r.state == music.Pending:
		s.status = loadingLyricsMessage
		if m.options.Demo {
			s.pendingUpdated = r.updated
		}
	case r.problem != nil && r.problem.HTTPStatus != 0:
		s.status = fmt.Sprintf("lyrics unavailable (HTTP %d)", r.problem.HTTPStatus)
	case r.problem != nil && r.problem.Category == "timeout":
		s.status = "lyrics request timed out"
	case r.problem != nil && r.problem.Category == "transport":
		s.status = "lyrics request failed"
	case r.problem != nil && r.problem.Category != "notfound" && r.problem.Category != "not_found":
		s.status = "lyrics unavailable"
	default:
		s.status = noLyricsMessage
	}
}

func sameLyricsLines(a, b []music.LyricLine) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func validLyricsURI(uri string) bool {
	return strings.HasPrefix(uri, "spotify:track:") && len(uri) > len("spotify:track:")
}

func (m *model) lyricsViewport() (int, int, int, int) {
	x, y, w, h := 0, 0, 0, 0
	if !m.lyrics.wantsLyrics() || m.lyrics.serviceUnavailable() || m.splash || m.logs.active || m.width <= 0 || m.height < 4 {
		return 0, 0, 0, 0
	}
	if m.overlay == artworkOverlayName {
		_, artY, _, artH := m.artRect()
		y = artY + artH
		x, w, h = 0, m.width, m.height-1-y
	} else if m.overlay == "" && m.hasPlayingTrack() {
		x, y, w, h = m.normalAudioRect()
	}
	if x >= m.width || w <= 0 || h <= 0 {
		return 0, 0, 0, 0
	}
	if m.lyrics.mode == AudioModes.BOTH && w >= 12 {
		x, w, _, _ = audioPanelColumns(x, w, m.overlay == artworkOverlayName)
	}
	return x, y, w, h
}

func (m *model) lyricsReady() bool {
	s := &m.lyrics
	return s.wantsLyrics() && !s.serviceUnavailable() && s.status == readyState && m.playback.Ready && validLyricsURI(m.playback.Track.URI) && s.uri == m.playback.Track.URI && s.account == m.playback.Account && len(s.document.Lines) > 0
}

func (m *model) scrollLyrics(direction int) {
	if !m.lyricsReady() {
		return
	}
	_, _, _, rows := m.lyricsViewport()
	if rows <= 0 {
		return
	}
	m.moveLyrics(direction * max(1, rows-1))
}

func (m *model) moveLyrics(delta int) {
	if !m.lyricsReady() || delta == 0 {
		return
	}
	_, _, _, rows := m.lyricsViewport()
	if rows <= 0 {
		return
	}
	s := &m.lyrics
	start := m.lyricsStart(rows)
	s.scroll = max(0, min(max(0, len(s.document.Lines)-rows), start+delta))
	s.manual = true
}

func (m *model) resumeLyrics() {
	if m.lyricsReady() {
		m.lyrics.manual = false
	}
}

func (m *model) lyricsStart(rows int) int {
	s := &m.lyrics
	maxStart := max(0, len(s.document.Lines)-rows)
	if !s.document.Synced || s.manual {
		return max(0, min(s.scroll, maxStart))
	}
	active := 0
	pos := m.playback.PositionMS - s.delayMS
	for i, line := range s.document.Lines {
		if line.StartMS > pos {
			break
		}
		active = i
	}
	return min(maxStart, max(0, active-rows/2))
}

func (m *model) wheelLyrics(event tea.MouseWheelMsg) bool {
	if !m.lyricsReady() {
		return false
	}
	x, y, w, h := m.lyricsViewport()
	mouse := event.Mouse()
	if w == 0 || mouse.X < x || mouse.X >= x+w || mouse.Y < y || mouse.Y >= y+h {
		return false
	}
	switch mouse.Button {
	case tea.MouseWheelUp:
		m.moveLyrics(-3)
	case tea.MouseWheelDown:
		m.moveLyrics(3)
	default:
		return false
	}
	return true
}

func (m *model) clampLyricsScroll() {
	if !m.lyrics.manual || !m.lyricsReady() {
		return
	}
	_, _, _, rows := m.lyricsViewport()
	if rows > 0 {
		m.lyrics.scroll = max(0, min(m.lyrics.scroll, max(0, len(m.lyrics.document.Lines)-rows)))
	}
}
func lyricsErrorLabel(err error) string {
	provider := "Spotify"
	var source interface{ LyricsSource() string }
	if errors.As(err, &source) && source.LyricsSource() == "lrclib" {
		provider = "LRCLIB"
	}
	var httpErr interface{ HTTPStatusCode() int }
	if errors.As(err, &httpErr) {
		return fmt.Sprintf("%s lyrics unavailable (HTTP %d)", provider, httpErr.HTTPStatusCode())
	}
	if provider == "LRCLIB" {
		return "lyrics unavailable on LRCLIB"
	}
	return spotifyLyricsUnavailable
}

type lyricsDelayKey struct{ account, uri, source string }

func (s *lyricsState) lookupDelay(key lyricsDelayKey) int64 {
	return s.delays[key]
}

func (s *lyricsState) rememberDelay(id lyricsDelayKey, offset int64) {
	if s.delays == nil {
		s.delays = make(map[lyricsDelayKey]int64)
	}
	for i, existing := range s.delayOrder {
		if existing == id {
			s.delayOrder = append(s.delayOrder[:i], s.delayOrder[i+1:]...)
			break
		}
	}
	s.delayOrder = append(s.delayOrder, id)
	s.delays[id] = offset
	if len(s.delayOrder) > 64 {
		delete(s.delays, s.delayOrder[0])
		s.delayOrder = s.delayOrder[1:]
	}
}

func (m *model) adjustLyricsDelay(key string) {
	if !m.lyrics.wantsLyrics() || m.lyrics.serviceUnavailable() {
		return
	}
	s := &m.lyrics
	id := lyricsDelayKey{m.playback.Account, m.playback.Track.URI, s.document.Source}
	if !m.playback.Ready || !validLyricsURI(id.uri) {
		return
	}
	if s.uri == id.uri && s.account == id.account && s.status == readyState && (!s.document.Synced || s.document.Instrumental) {
		s.flash("timing adjustment requires synchronized lyrics", m)
		return
	}
	if s.uri != id.uri || s.account != id.account {
		return // A document for this identity has not arrived yet.
	}
	switch key {
	case ".":
		s.delayMS = min(5000, s.delayMS+100)
	case ",":
		s.delayMS = max(-5000, s.delayMS-100)
	case "0":
		s.delayMS = 0
	default:
		return
	}
	s.rememberDelay(id, s.delayMS)
	message := fmt.Sprintf("lyrics delay %+dms", s.delayMS)
	if m.lyricsOffsetWriter != nil && id.source != "" && (s.pending[id] != 0 || len(s.pending) < 64) {
		s.serial++
		if s.pending == nil {
			s.pending = make(map[lyricsDelayKey]uint64)
		}
		if m.lyricsOffsetWriter.submit(lyricsOffsetWrite{id: id, offset: s.delayMS, serial: s.serial}) {
			s.pending[id] = s.serial
		} else {
			message += " (not saved)"
		}
	} else {
		message += " (not saved)"
	}
	s.flash(message, m)
}

func (s *lyricsState) flash(message string, m *model) {
	if s.flashUntil.IsZero() || m.status != s.flashStatus {
		s.previousStatus = m.status
	}
	s.flashStatus = message
	m.status = message
	s.flashUntil = time.Now().Add(2 * time.Second)
}
func (m *model) drawAudioPanel(b uv.Screen, x, y, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	if m.lyrics.serviceUnavailable() && m.lyrics.wantsLyrics() {
		m.spectrum(b, x, y, w, h)
		return
	}
	switch m.lyrics.mode {
	case AudioModes.NONE:
		return
	case AudioModes.SPECTRUM:
		m.spectrum(b, x, y, w, h)
	case AudioModes.BOTH:
		if w >= 12 {
			lyricsX, lyricsWidth, spectrumX, spectrumWidth := audioPanelColumns(x, w, m.overlay == artworkOverlayName)
			m.drawLyricsPanel(b, lyricsX, y, lyricsWidth, h)
			if m.playback.Playing {
				m.spectrum(b, spectrumX, y, spectrumWidth, h)
			}
			return
		}
		fallthrough
	default:
		m.drawLyricsPanel(b, x, y, w, h)
	}
}

// audioPanelColumns reserves one cell between panes when both fit. Fullscreen
// divides the whole width evenly; normal mode gives lyrics two thirds.
func audioPanelColumns(x, w int, fullscreen bool) (int, int, int, int) {
	if w <= 0 {
		return x, 0, x, 0
	}
	if w < 3 {
		return x, w, x + w, 0
	}
	lyricsWidth := (w - 1) * 2 / 3
	if fullscreen {
		lyricsWidth = (w - 1) / 2
	}
	return x, lyricsWidth, x + lyricsWidth + 1, w - lyricsWidth - 1
}

func (m *model) drawLyricsPanel(b uv.Screen, x, y, w, h int) {
	s := m.lyrics
	if !m.playback.Ready || !validLyricsURI(m.playback.Track.URI) || s.uri != m.playback.Track.URI || s.account != m.playback.Account {
		text := nothingPlayingMessage
		switch {
		case !m.playback.Ready:
			text = "connect to Spotify for lyrics"
		case strings.HasPrefix(m.playback.Track.URI, "spotify:episode:"):
			text = "lyrics unsupported for episodes"
		case m.playback.Track.URI != "":
			text = spotifyLyricsUnavailable
		}
		m.lyricsLine(b, x, y, w, text, false)
		return
	}
	if s.status != readyState || len(s.document.Lines) == 0 {
		text := s.status
		if text == "" {
			text = spotifyLyricsUnavailable
		}
		if text == readyState {
			text = noLyricsMessage
			if s.document.Instrumental {
				text = "instrumental"
			}
		}
		m.lyricsLine(b, x, y, w, text, false)
		return
	}
	lines := s.document.Lines
	active := 0
	highlighted := false
	if s.document.Synced {
		pos := m.playback.PositionMS - s.delayMS
		for i, line := range lines {
			if line.StartMS <= pos {
				active = i
			} else {
				break
			}
		}
		line := lines[active]
		highlighted = pos >= line.StartMS && (line.EndMS == 0 || pos < line.EndMS) && strings.TrimSpace(line.Text) != ""
		if active+1 < len(lines) && pos >= lines[active+1].StartMS {
			highlighted = false
		}
	}
	body := h
	start := m.lyricsStart(body)
	for row := 0; row < body && start+row < len(lines); row++ {
		index := start + row
		m.lyricsLine(b, x, y+row, w, lines[index].Text, s.document.Synced && highlighted && index == active)
	}
}
func (m *model) lyricsLine(b uv.Screen, x, y, w int, text string, active bool) {
	text = tableText(text)
	text = ansi.Truncate(text, w, "")
	offset := max(0, (w-ansi.StringWidth(text))/2)
	colour := m.palette.Subtle
	if active {
		colour = m.palette.Primary
	}
	m.line(b, x+offset, y, w-offset, text, colour)
}
