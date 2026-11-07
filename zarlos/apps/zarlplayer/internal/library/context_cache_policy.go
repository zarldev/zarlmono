package library

import (
	"strings"
	"time"
)

// defaultContextInterval keeps immutable Spotify album/track contexts fresh longer;
// mutable playlists and unrecognized IDs retain the hourly refresh interval.
func defaultContextInterval(id string) time.Duration {
	if (strings.HasPrefix(id, "spotify:album:") && len(id) > len("spotify:album:")) ||
		(strings.HasPrefix(id, "spotify:track:") && len(id) > len("spotify:track:")) {
		return 7 * 24 * time.Hour
	}
	return time.Hour
}
