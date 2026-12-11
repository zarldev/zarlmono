package service_test

import (
	"context"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// readFixtureLyricsFallback provides a deterministic fallback through the public contract.
type readFixtureLyricsFallback struct{}

func (readFixtureLyricsFallback) Lyrics(context.Context, music.Track) (music.Lyrics, error) {
	return music.Lyrics{}, nil
}
