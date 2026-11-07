package music

import "time"

// CachedTrack is account-scoped object metadata, not a playlist entry.
type CachedTrack struct {
	Track     Track
	CheckedAt time.Time
}
