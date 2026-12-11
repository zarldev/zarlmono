package ui

import (
	"context"
	"errors"
	"io"
	"sync"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Session owns a player model and its background read, artwork, authorization,
// and preference workers. Init, Update and View must run on one event-loop thread.
// Stop that event loop before Close; the borrowed music service outlives Close.
type Session struct {
	model       *model
	cancel      context.CancelFunc
	restoreDone <-chan struct{}
	closeOnce   sync.Once
}

// NewSession starts the workers used by the interactive player. Embedders must
// call Close, including when their event loop fails to start. NewModel remains
// the worker-free alternative for static rendering.
func NewSession(ctx context.Context, service music.Service, options Options) (*Session, error) {
	if service == nil {
		return nil, errors.New("player service is nil")
	}
	if options.ArtworkCacheMiB < 0 || options.ArtworkCacheMiB > 8192 || (options.ArtworkCacheMiB != 0 && options.ArtworkCacheMiB < 16) || options.ArtworkCacheEntries < 0 || options.ArtworkCacheEntries > 65536 {
		return nil, errors.New("invalid artwork cache limits: MiB must be 0 or 16..8192; entries 0 or 1..65536")
	}
	owned, cancel := context.WithCancel(ctx)
	m := newModel(owned, service, options)
	s := &Session{model: m, cancel: cancel}
	m.startPreviewLoader()
	m.headerArt = newPreviewLoader(owned, m.getArtwork)
	m.updates = newRetrievalUpdates(owned)
	m.lyrics.loader = newLyricsLoader(owned, nil)
	m.lyrics.loader.get = func(ctx context.Context, uri string) (music.Result, error) {
		return service.Get(ctx, music.TRACK, uri, music.Query{Parts: music.Metadata | music.LyricsPart})
	}
	m.lyricsOffsetWriter = newLyricsOffsetStore(owned, service)
	if options.AutoUnlock {
		m.restoreResult, s.restoreDone = startSessionRestore(owned, service)
	}
	return s, nil
}

// AttachGraphics installs a renderer for the session before Init or View. The
// caller retains ownership of w and must stop the event loop before Close.
func (s *Session) AttachGraphics(w io.Writer) *GraphicsOutput {
	output := NewGraphicsOutput(w)
	s.model.output = output.output
	return output
}

// Init returns the player's initial library, selection, and timer commands.
func (s *Session) Init() tea.Cmd { return s.model.Init() }

// Update applies one event while retaining ownership of the player's workers.
func (s *Session) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, cmd := s.model.Update(msg)
	return s, cmd
}

// View renders the current player state without starting reads.
func (s *Session) View() tea.View { return s.model.View() }

// Close flushes pending lyric offsets, cancels outstanding work, and joins every
// worker before returning. Repeated calls have no effect.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		m := s.model
		m.lyricsOffsetWriter.Close()
		m.cancelCatalogSearch()
		s.cancel()
		m.preview.loader.Close()
		m.headerArt.Close()
		m.lyrics.loader.Close()
		m.updates.Close()
		m.libraryAuth.stopAndWait()
		if s.restoreDone != nil {
			<-s.restoreDone
		}
	})
}
