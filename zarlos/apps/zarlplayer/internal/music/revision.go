package music

import "errors"

// ErrPlaylistChanged indicates that the source revision changed while resolving a playlist.
var ErrPlaylistChanged = errors.New("playlist changed during resolution")

// ErrPlaylistRevisionUnavailable indicates that consistency could not be verified.
var ErrPlaylistRevisionUnavailable = errors.New("playlist revision unavailable; cannot verify a consistent snapshot")
