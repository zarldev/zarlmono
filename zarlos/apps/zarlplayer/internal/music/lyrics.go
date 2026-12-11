package music

import "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/lyrics"

// LyricLine preserves the public music alias and on-disk JSON shape.
type LyricLine = lyrics.Line
type Lyrics = lyrics.Document
type LyricsHTTPError = lyrics.HTTPError

var (
	ErrLyricsUnavailable = lyrics.ErrUnavailable
	ErrLyricsUnsupported = lyrics.ErrUnsupported
	ErrLyricsInvalid     = lyrics.ErrInvalid
)
