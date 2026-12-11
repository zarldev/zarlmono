package ui

import (
	"context"
	"sync"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type previewRequest struct {
	url     string
	gen     uint64
	serial  uint64
	ref     music.Ref
	query   music.Query
	account string
}
type previewResult struct {
	previewRequest
	art    artwork
	entity music.Result
	err    error
}
type previewLoader struct {
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	requests chan previewRequest
	results  chan previewResult
	mu       sync.Mutex
	active   context.CancelFunc
	serial   uint64
	load     func(context.Context, string) artwork // header artwork requests
	get      music.Getter                          // selected entity; never used by the playing header
}

func newPreviewLoader(parent context.Context, load func(context.Context, string) artwork) *previewLoader {
	ctx, cancel := context.WithCancel(parent)
	l := &previewLoader{ctx: ctx, cancel: cancel, done: make(chan struct{}), requests: make(chan previewRequest, 1), results: make(chan previewResult, 1), load: load}
	go l.run()
	return l
}
func (l *previewLoader) cancelActive() {
	l.mu.Lock()
	l.serial++
	select {
	case <-l.requests:
	default:
	}
	if l.active != nil {
		l.active()
	}
	l.mu.Unlock()
}
func (l *previewLoader) submit(r previewRequest) {
	l.cancelActive()
	l.mu.Lock()
	r.serial = l.serial
	select {
	case <-l.requests:
	default:
	}
	select {
	case l.requests <- r:
	case <-l.ctx.Done():
	}
	l.mu.Unlock()
}
func (l *previewLoader) run() {
	defer close(l.done)
	for {
		select {
		case <-l.ctx.Done():
			return
		case r := <-l.requests:
			// A request replaced while the worker was completing an earlier load is discarded.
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
			var previous <-chan struct{}
			for {
				var art artwork
				var entity music.Result
				var err error
				if r.ref.ID != "" {
					entity, err = l.get.Get(ctx, r.ref.Kind, r.ref.ID, r.query)
					component := entity.Artwork
					if component == nil {
						if track, ok := entity.Value.(music.TrackDetails); ok {
							component = &track.Artwork
						}
					}
					art.url = r.url
					if component != nil && component.Asset != nil {
						art.png, art.width, art.height = component.Asset.PNG, component.Asset.Width, component.Asset.Height
						art.fallbackRows, art.preparedVersion = component.Asset.FallbackRows, component.Asset.PreparedVersion
						if art.url == "" {
							art.url = component.Asset.ID
						}
					}
					art.err = err
				} else if l.load != nil {
					art = l.load(ctx, r.url)
				}
				l.mu.Lock()
				valid := r.serial == l.serial && ctx.Err() == nil && l.ctx.Err() == nil
				l.mu.Unlock()
				if !valid {
					break
				}
				result := previewResult{previewRequest: r, art: art, entity: entity, err: err}
				select {
				case <-l.results:
				default:
				}
				select {
				case l.results <- result:
				case <-ctx.Done():
				}
				if entity.Updated == nil || entity.Updated == previous || err != nil {
					break
				}
				previous = entity.Updated
				select {
				case <-entity.Updated:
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
func (l *previewLoader) Close() {
	if l == nil {
		return
	}
	l.cancel()
	l.cancelActive()
	<-l.done
}
func (m *model) startPreviewLoader() {
	m.preview.loader = newPreviewLoader(m.ctx, nil)
	m.preview.loader.get = m.service
}

func (m *model) getArtwork(ctx context.Context, url string) artwork {
	a := artwork{url: url}
	r, err := m.service.Get(ctx, music.ARTWORK, url, music.Query{Parts: music.ArtworkPart})
	if err != nil {
		a.err = err
		return a
	}
	value, ok := r.Value.(music.Artwork)
	if !ok {
		a.err = music.ErrUnsupported
		return a
	}
	a.png, a.width, a.height = value.PNG, value.Width, value.Height
	a.fallbackRows, a.preparedVersion = value.FallbackRows, value.PreparedVersion
	return a
}
