package ui

import (
	"regexp"
	"strings"
)

var (
	savedStatusCode = regexp.MustCompile(`(?i)\b(?:HTTP(?:/[0-9.]+)?|status(?:\s+code)?(?:\s+from\s+[^:\n]+)?)[\s:=]+([1-5][0-9]{2})\b`)
)

const (
	savedAlbumsKind  = "albums"
	savedArtistsKind = "artists"
)

// savedFailure only treats explicit error states as failures. Focus wins when
// both saved collections have failed; playlists and connection states do not.
func (m *model) savedFailure() (string, string) {
	artists, albums := m.collections.ArtistState, m.collections.AlbumState
	failed := func(state string) bool {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(state)), "error:")
	}
	switch {
	case m.homeColumn == 1 && failed(artists):
		return savedArtistsKind, artists
	case m.homeColumn == 2 && failed(albums):
		return savedAlbumsKind, albums
	case failed(artists):
		return savedArtistsKind, artists
	case failed(albums):
		return savedAlbumsKind, albums
	default:
		return "", ""
	}
}

func (m *model) savedFailureStatus() string {
	kind, detail := m.savedFailure()
	if kind == "" {
		return ""
	}
	clean := strings.TrimSpace(tableText(detail))
	if code := httpFailureCode(clean); code != "" {
		if code == "403" {
			return "saved " + kind + " unavailable: HTTP 403 (access denied)"
		}
		return "saved " + kind + ": HTTP " + code
	}
	return "saved " + kind + ": " + clean
}

func httpFailureCode(detail string) string {
	matches := savedStatusCode.FindAllStringSubmatch(tableText(detail), -1)
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1][1]
}

func (m *model) openSavedError() {
	_, detail := m.savedFailure()
	if detail == "" {
		return
	}
	m.detailError = detail
	m.detailTitle = "saved collection error"
	m.overlay = "error"
}
