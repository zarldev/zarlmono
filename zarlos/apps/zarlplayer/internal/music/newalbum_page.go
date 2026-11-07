package music

import "time"

// AlbumPage is one provider page of an artist's discography, not saved membership.
// NextOffset is -1 only when Complete; callers merge and cache pages themselves.
type AlbumPage struct {
	ArtistURI string `json:"ArtistURI"`
	// Scope distinguishes release-only cursors from older all-groups pagination.
	Scope      string      `json:"scope,omitempty"`
	Albums     []SavedItem `json:"Albums"`
	Offset     int         `json:"Offset"`
	NextOffset int         `json:"NextOffset"`
	Complete   bool        `json:"Complete"`
	CheckedAt  time.Time   `json:"CheckedAt"`
	// RetrievedFrom describes this resolution only; it is not persisted metadata.
	RetrievedFrom Layer `json:"-"`
}
