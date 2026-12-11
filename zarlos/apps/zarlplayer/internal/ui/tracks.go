package ui

import (
	"strconv"
	"strings"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Old cache snapshots may still contain the resolver's unsupported-item rows.
// Keep the stored snapshot intact, but never offer those entries for selection
// or pass them into the playback context started from this view.
func browsableTracks(tracks []music.Track) []music.Track {
	visible := make([]music.Track, 0, len(tracks))
	for _, track := range tracks {
		if track.Title == "Unavailable or unsupported playlist item" || strings.HasPrefix(track.URI, "unavailable:") {
			continue
		}
		visible = append(visible, track)
	}
	return visible
}

func (m *model) readPlayback() music.Playback {
	state := m.service.Snapshot()
	state.Queue = browsableTracks(state.Queue)
	return state
}

func quietStatus(status string) string {
	switch status {
	case "cached", refreshingState, "updated", "done":
		return ""
	}
	if strings.HasSuffix(status, " cached tracks") {
		return ""
	}
	if fields := strings.Fields(status); len(fields) == 3 && fields[1] == "saved" && fields[2] == playlistsLabel {
		if count, err := strconv.Atoi(fields[0]); err == nil && count >= 0 {
			return ""
		}
	}
	return status
}
