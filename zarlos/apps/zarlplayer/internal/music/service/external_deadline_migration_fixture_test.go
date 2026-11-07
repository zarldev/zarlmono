package service_test

import (
	"context"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type deadlineCancelFallback struct {
	cancel context.CancelFunc
	calls  int
}

func (p *deadlineCancelFallback) Lyrics(context.Context, music.Track) (music.Lyrics, error) {
	p.calls++
	p.cancel()
	return music.Lyrics{}, &music.LyricsHTTPError{Status: 429, RetryAfter: time.Hour}
}
