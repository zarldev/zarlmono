package playback

import (
	"strconv"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// PlaylistEntry converts provider context metadata, preserving each entry's timestamp.
func PlaylistEntry(uri string, metadata map[string]string) music.Track {
	t := music.Track{URI: uri}
	raw, ok := metadata["added_at"]
	if !ok {
		return t
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	// Reject seconds, overflow, and implausible dates rather than guessing units.
	if err != nil || ms < 1_000_000_000_000 || ms >= 4_102_444_800_000 {
		return t
	}
	t.AddedAt = time.UnixMilli(ms).UTC()
	return t
}
