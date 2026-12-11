package ui

import (
	"context"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type libraryAuthResult struct{ err error }

// libraryAuthFlow owns the PKCE callback goroutine and is cancelled/joined by
// the UI Run lifetime. It does not open a browser.
type libraryAuthFlow struct {
	cancel context.CancelFunc
	url    <-chan string
	result <-chan libraryAuthResult
	done   <-chan struct{}
}

func startLibraryAuth(parent context.Context, service music.Service) *libraryAuthFlow {
	authorizer, ok := service.(interface {
		AuthorizeSavedLibrary(context.Context, func(string)) error
	})
	if !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	urls := make(chan string, 1)
	result := make(chan libraryAuthResult, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := authorizer.AuthorizeSavedLibrary(ctx, func(raw string) {
			select {
			case urls <- raw:
			case <-ctx.Done():
			}
		})
		result <- libraryAuthResult{err: err}
	}()
	return &libraryAuthFlow{cancel: cancel, url: urls, result: result, done: done}
}

func (f *libraryAuthFlow) stopAndWait() {
	if f == nil {
		return
	}
	f.cancel()
	<-f.done
}
