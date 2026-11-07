package ui

import (
	"context"
	"reflect"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type lyricsRequest struct {
	uri, account string
	gen          uint64
	serial       uint64
}
type lyricsResult struct {
	lyricsRequest
	document           music.Lyrics
	source             string
	state              music.State
	problem            *music.Problem
	checkedAt, retryAt time.Time
	updated            <-chan struct{}
	err                error
}
type lyricsLoader struct {
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	requests chan lyricsRequest
	results  chan lyricsResult
	mu       sync.Mutex
	active   context.CancelFunc
	serial   uint64
	load     func(context.Context, string) (music.Lyrics, error)
	get      func(context.Context, string) (music.Result, error)
}

func newLyricsLoader(parent context.Context, load func(context.Context, string) (music.Lyrics, error)) *lyricsLoader {
	ctx, cancel := context.WithCancel(parent)
	l := &lyricsLoader{ctx: ctx, cancel: cancel, done: make(chan struct{}), requests: make(chan lyricsRequest, 1), results: make(chan lyricsResult, 1), load: load}
	go l.run()
	return l
}
func (l *lyricsLoader) cancelActive() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.serial++
	select {
	case <-l.requests:
	default:
	}
	if l.active != nil {
		l.active()
	}
}
func (l *lyricsLoader) submit(r lyricsRequest) {
	l.cancelActive()
	l.mu.Lock()
	defer l.mu.Unlock()
	r.serial = l.serial
	select {
	case <-l.requests:
	default:
	}
	select {
	case l.requests <- r:
	case <-l.ctx.Done():
	}
}
func (l *lyricsLoader) run() {
	defer close(l.done)
	for {
		select {
		case <-l.ctx.Done():
			return
		case r := <-l.requests:
			select {
			case newer := <-l.requests:
				r = newer
			default:
			}
			ctx, cancel := context.WithCancel(l.ctx)
			l.mu.Lock()
			if r.serial != l.serial || l.ctx.Err() != nil {
				l.mu.Unlock()
				cancel()
				continue
			}
			l.active = cancel
			l.mu.Unlock()
			var closedSnapshot *lyricsResult
			for {
				var result lyricsResult
				result.lyricsRequest = r
				if l.get != nil {
					value, err := l.get(ctx, r.uri)
					result.err = err
					if err == nil {
						result.state = value.State.State
						result.updated = value.Updated
						if details, ok := value.Value.(music.TrackDetails); ok {
							component := details.Lyrics
							result.source = component.Source
							result.document = component.Document
							result.document.Lines = append([]music.LyricLine(nil), component.Document.Lines...)
							result.state = component.State
							result.checkedAt, result.retryAt = component.CheckedAt, component.RetryAt
							if component.Problem != nil {
								problem := *component.Problem
								result.problem = &problem
							}
						} else {
							result.err = music.ErrUnsupported
						}
					}
				} else {
					result.document, result.err = l.load(ctx, r.uri)
				}
				if ctx.Err() != nil {
					break
				}
				if closedSnapshot != nil && result.updated == closedSnapshot.updated && result.state == closedSnapshot.state && result.checkedAt.Equal(closedSnapshot.checkedAt) && result.retryAt.Equal(closedSnapshot.retryAt) && reflect.DeepEqual(result.document, closedSnapshot.document) && reflect.DeepEqual(result.problem, closedSnapshot.problem) {
					break
				}
				closedSnapshot = nil
				select {
				case <-l.results:
				default:
				}
				select {
				case l.results <- result:
				case <-ctx.Done():
				}
				if result.updated == nil || result.err != nil || result.state == music.Unavailable || result.state == music.Ready {
					break
				}
				select {
				case _, open := <-result.updated:
					if !open {
						closed := result
						closedSnapshot = &closed
					}
				case <-ctx.Done():
				}
				if ctx.Err() != nil {
					break
				}
			}
			l.mu.Lock()
			l.active = nil
			l.mu.Unlock()
			cancel()
		}
	}
}
func (l *lyricsLoader) Close() {
	if l == nil {
		return
	}
	l.cancel()
	l.cancelActive()
	<-l.done
}
