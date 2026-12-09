package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

const (
	pageArtist  = "Artist"
	pageTracks  = "Tracks"
	pageLibrary = "Library"
)

// requestStatusFromProblem copies structured request metadata without reinterpreting
// a retry duration or parsing a display/error string.
func requestStatusFromProblem(p *music.Problem, defaultOperation string) music.RequestStatus {
	if p == nil {
		return music.RequestStatus{}
	}
	op := p.Operation
	if op == "" {
		op = defaultOperation
	}
	return music.RequestStatus{
		Operation: op, HTTPStatus: p.HTTPStatus, RetryAt: p.RetryAt,
		RetryAfterPresent: p.RetryAfterPresent, LocalCooldown: p.FromCooldown,
	}
}
func (m *model) requestStatusLine(now time.Time) string {
	s := m.requestStatus
	if s.HTTPStatus == 0 {
		return ""
	}
	// The operation is a controlled provider label, not arbitrary error text.
	op := s.Operation
	if op == "" {
		op = "Spotify Web API"
	}
	parts := []string{op, strconv.Itoa(s.HTTPStatus)}
	if s.HTTPStatus == 429 {
		if s.RetryAt.IsZero() || !now.Before(s.RetryAt) {
			parts = append(parts, "retry due")
		} else {
			remaining := int(s.RetryAt.Sub(now).Seconds() + .999)
			parts = append(parts, fmt.Sprintf("retry %dm%02ds", remaining/60, remaining%60))
		}
	}
	if m.page == pageArtist {
		count := len(m.artistDiscography)
		if count == 0 {
			count = len(m.artistAlbums())
		}
		parts = append(parts, fmt.Sprintf("%d cached", count))
	}
	if s.LocalCooldown {
		parts = append(parts, "cooldown")
	} else {
		parts = append(parts, "server")
	}
	if s.RetryAfterPresent {
		parts = append(parts, "Retry-After")
	}
	return strings.Join(parts, " · ")
}

func (m *model) requestStatusDetails(now time.Time) string {
	s := m.requestStatus
	if s.HTTPStatus == 0 {
		return ""
	}
	text := m.requestStatusLine(now)
	if !s.RetryAt.IsZero() {
		text += "\nRetry at (UTC): " + s.RetryAt.UTC().Format(time.RFC3339)
	}
	if m.page == pageArtist && !m.artistPageComplete {
		text += "\nCached catalogue may be partial; refresh via m menu."
	}
	return text
}

// queueStatus uses the dispatched track, not the current selection (which may
// have moved by the time the action completes). The bottom bar clips long text.
func queueStatus(action music.Action) string {
	status := "enqueued"
	if action.Kind == playNextAction {
		status = "queued next"
	}
	title := strings.TrimSpace(tableText(action.Track.Title))
	artist := strings.TrimSpace(tableText(action.Track.Artist))
	if title == "" {
		return status
	}
	if artist == "" {
		return status + ": " + title
	}
	return status + ": " + artist + " — " + title
}

func (m *model) footerStatus(now time.Time) (string, theme.Color) {
	switch {
	case m.playback.Error != "":
		return m.playback.Error, m.palette.Error
	case m.commandError != "":
		return m.commandError, m.palette.Error
	case m.lyrics.serviceUnavailable() && m.lyrics.wantsLyrics():
		if m.requestStatus.HTTPStatus == 503 {
			return m.requestStatusLine(now), m.palette.Error
		}
		return m.lyrics.status, m.palette.Error
	case m.requestStatus.HTTPStatus != 0 && (m.page == pageArtist || (m.page == pageTracks && (m.requestStatus.Operation == "playlist" || m.requestStatus.Operation == "playlist refresh"))):
		if m.requestStatus.HTTPStatus == 429 {
			return m.requestStatusLine(now), m.palette.Warning
		}
		return m.requestStatusLine(now), m.palette.Error
	case m.page == pageArtist && m.artistPageError:
		return m.artistDiscographyState, m.palette.Error
	case m.playlistRefreshStatus() != "":
		return m.playlistRefreshStatus(), m.palette.Warning
	case m.page == pageLibrary && m.requestStatus.HTTPStatus != 0:
		if m.requestStatus.HTTPStatus == 429 {
			return m.requestStatusLine(now), m.palette.Warning
		}
		return m.requestStatusLine(now), m.palette.Error
	case m.page == pageLibrary && m.savedFailureStatus() != "":
		return m.savedFailureStatus(), m.palette.Warning
	case m.lyrics.wantsLyrics() && !m.playback.Ready:
		return "connect to Spotify for lyrics", m.palette.Warning
	case m.busy:
		return "working…  " + quietStatus(m.status), m.palette.Subtle
	case quietStatus(m.status) != "":
		return quietStatus(m.status), m.palette.Subtle
	case !m.hasPlayingTrack():
		return nothingPlayingMessage, m.palette.Subtle
	default:
		// In the compact header, expose these controls without inserting a
		// metadata row or taking space from progress and browser content.
		if m.headerMediaRows() <= 6 {
			return m.playbackModes(), m.palette.Subtle
		}
		return "", m.palette.Subtle
	}
}

// playlistRefreshStatus is a background warning, not a playback or volume error.
// Foreground failures take priority; the complete refresh cause stays available
// in the existing error detail view.
func (m *model) playlistRefreshStatus() string {
	if m.page != pageTracks || m.refreshError == "" || m.commandError != "" || m.playback.Error != "" {
		return ""
	}
	if code := httpFailureCode(m.refreshError); code != "" {
		return "playlist refresh: HTTP " + code + " (cached tracks retained)"
	}
	return "playlist refresh: " + m.refreshError
}
