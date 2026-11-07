package lyrics

import (
	"errors"
	"fmt"
	"time"
)

// Document is a normalized lyric document, independent of its source wire format.
type Document struct {
	TrackURI     string
	Synced       bool
	Language     string
	Provider     string
	Instrumental bool
	Source       string
	Lines        []Line
	// OffsetMS delays synced lyric highlighting by subtracting it from playback position.
	// OffsetSet distinguishes an explicit zero from an unset local preference.
	OffsetMS     int64 `json:"-"`
	OffsetSet    bool  `json:"-"`
	Cached       bool
	RefreshError string
}
type Line struct {
	StartMS int64
	EndMS   int64
	Text    string
}

var ErrUnavailable = errors.New("lyrics unavailable")
var ErrUnsupported = errors.New("lyrics unsupported")
var ErrInvalid = errors.New("invalid lyrics")

type HTTPError struct {
	Status     int
	RetryAfter time.Duration
}

func (e HTTPError) Error() string       { return fmt.Sprintf("lyrics HTTP status %d", e.Status) }
func (e HTTPError) HTTPStatusCode() int { return e.Status }

// Query contains metadata needed by source adapters; no provider account is implied.
type Query struct {
	TrackID, Title, Artist, Album string
	DurationMS                    int64
}
