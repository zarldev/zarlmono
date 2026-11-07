package ui

import (
	"context"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Run owns this worker and joins done before returning. The buffered result does
// not need a live renderer or an unbounded Program.Send to let shutdown finish.
func startSessionRestore(ctx context.Context, service music.Service) (<-chan restored, <-chan struct{}) {
	restorer, ok := service.(interface{ Restore(context.Context) error })
	if !ok {
		return nil, nil
	}
	result, done := make(chan restored, 1), make(chan struct{})
	go func() {
		defer close(done)
		bounded, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		result <- restored{err: restorer.Restore(bounded)}
	}()
	return result, done
}
