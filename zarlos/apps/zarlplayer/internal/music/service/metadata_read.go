package service

import (
	"context"
	"sync"
)

// metadataReadContext admits a public cached read into the Close fence and
// cancels it when either the caller or the service stops.
func (s *Service) metadataReadContext(caller context.Context) (context.Context, func(), error) {
	s.savedMu.Lock()
	if s.savedClosed || s.ctx.Err() != nil {
		s.savedMu.Unlock()
		return nil, nil, context.Canceled
	}
	if err := caller.Err(); err != nil {
		s.savedMu.Unlock()
		return nil, nil, err
	}
	s.savedWG.Add(1)
	s.savedMu.Unlock()

	ctx, cancel := context.WithCancel(caller)
	stop := context.AfterFunc(s.ctx, cancel)
	var once sync.Once
	release := func() {
		once.Do(func() {
			stop()
			cancel()
			s.savedWG.Done()
		})
	}
	if s.ctx.Err() != nil {
		cancel()
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, nil, err
	}
	return ctx, release, nil
}
