package ui

import (
	"context"
	"errors"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type lyricsFallbackService interface {
	LyricsFallbackAvailable() bool
	LyricsFallbackConsent(context.Context) (bool, error)
	SetLyricsFallbackConsent(context.Context, bool) error
}

type lyricsConsentResult struct {
	account string
	gen     uint64
	allow   bool
	err     error
}
type lyricsConsentState struct {
	gen     uint64
	account string
	known   bool
	allowed bool
	err     error
}
type lyricsConsentLookup struct {
	account string
	gen     uint64
	allowed bool
	err     error
}

func (m *model) lyricsFallbackAvailable() bool {
	s, ok := m.service.(lyricsFallbackService)
	return ok && !m.options.Demo && s.LyricsFallbackAvailable()
}

func (m *model) openLyricsConsent() tea.Cmd {
	s, ok := m.service.(lyricsFallbackService)
	if !ok || m.options.Demo || !s.LyricsFallbackAvailable() || !m.lyrics.wantsLyrics() || m.lyrics.consentPending || !m.playback.Ready || !validLyricsURI(m.playback.Track.URI) {
		return nil
	}
	if m.overlay != "" && m.overlay != artworkOverlayName {
		return nil
	}
	m.lyrics.consent.gen++
	gen, account := m.lyrics.consent.gen, m.playback.Account
	m.lyrics.consent.account = account
	m.lyrics.consent.known = false
	m.lyrics.consent.err = nil
	m.interactionReturnOverlay = m.overlay
	m.overlay = lyricsConsentOverlayName
	m.resetInteractionScroll()
	service, ctx := m.service, m.ctx
	return func() tea.Msg {
		// Only the local account-scoped SQLite preference is queried.
		if account == "" || service.Snapshot().Account != account {
			return lyricsConsentLookup{account: account, gen: gen, err: errors.New("library not connected")}
		}
		allowed, err := s.LyricsFallbackConsent(ctx)
		return lyricsConsentLookup{account: account, gen: gen, allowed: allowed, err: err}
	}
}
func (m *model) receiveLyricsConsentLookup(r lyricsConsentLookup) {
	c := &m.lyrics.consent
	if m.overlay == lyricsConsentOverlayName && (m.playback.Account != r.account || m.service.Snapshot().Account != r.account) {
		m.closeOverlay()
		c.known = false
		return
	}
	if m.overlay != lyricsConsentOverlayName || !m.lyrics.wantsLyrics() || !m.playback.Ready || c.account != r.account || c.gen != r.gen || m.lyrics.account != r.account {
		return
	}
	c.known, c.allowed, c.err = true, r.allowed, r.err
}

func (m *model) setLyricsFallback(allow bool) tea.Cmd {
	s, ok := m.service.(lyricsFallbackService)
	c := m.lyrics.consent
	if !ok || !m.lyricsFallbackAvailable() || m.lyrics.consentPending || !m.lyrics.wantsLyrics() || m.overlay != lyricsConsentOverlayName || !c.known || c.err != nil || c.account != m.playback.Account || (allow && c.allowed) || (!allow && !c.allowed) {
		return nil
	}
	account, gen := c.account, c.gen
	service, ctx := m.service, m.ctx
	m.lyrics.consentPending = true
	m.closeOverlay()
	m.lyrics.status = "saving lyrics source…"
	return func() tea.Msg {
		var err error
		if explicit, ok := service.(interface {
			SetLyricsFallbackConsentForAccount(context.Context, string, bool) error
		}); ok {
			err = explicit.SetLyricsFallbackConsentForAccount(ctx, account, allow)
		} else if service.Snapshot().Account != account {
			err = errors.New("library not connected")
		} else {
			err = s.SetLyricsFallbackConsent(ctx, allow)
		}
		return lyricsConsentResult{account: account, gen: gen, allow: allow, err: err}
	}
}
func (m *model) receiveLyricsConsent(r lyricsConsentResult) {
	if r.account != m.lyrics.consent.account || r.gen != m.lyrics.consent.gen {
		return
	}
	m.lyrics.consentPending = false
	if r.account != m.playback.Account || !m.lyrics.wantsLyrics() {
		return
	}
	if r.err != nil {
		m.lyrics.status = "lyrics source could not be saved · m menu to retry"
		return
	}
	m.lyrics.document = music.Lyrics{}
	m.lyrics.scroll = 0
	m.lyrics.gen++
	if m.lyrics.loader != nil {
		m.lyrics.loader.cancelActive()
	}
	if !r.allow {
		m.lyrics.status = "LRCLIB disabled · Spotify lyrics only"
		return
	}
	m.lyrics.status = ""
	m.lyricsTick(time.Now())
	if m.lyrics.status == loadingLyricsMessage {
		m.lyrics.status = "LRCLIB enabled; loading lyrics…"
	}
}
