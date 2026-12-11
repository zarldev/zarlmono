package service

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/diagnostics"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const logsWindow = 30 * time.Second

type logState struct {
	recorder *diagnostics.Recorder
	mu       sync.Mutex
	recent   map[string]time.Time
}

// logRecorder is initialized under Service.mu, including for zero-value test services.
func (s *Service) logRecorder() *logState {
	s.mu.Lock()
	if s.record == nil {
		s.record = &logState{recorder: diagnostics.New(1000, 1<<20), recent: make(map[string]time.Time)}
	}
	r := s.record
	s.mu.Unlock()
	return r
}

func safeKind(k music.Kind) string {
	switch k {
	case music.TRACK, music.ALBUM, music.ARTIST, music.PLAYLIST, music.COLLECTION, music.LYRICS, music.ARTWORK:
		return string(k)
	default:
		return "entity"
	}
}

func safeComponent(source string) string {
	switch source {
	case sourceSpotify, sourceLRCLIB, componentArtwork, componentPlayback, componentLocal, componentAlternative:
		return source
	case operationAlbumProvider, operationSavedLibrary, operationSavedPlaylists:
		return componentProvider
	case "local album":
		return componentLocal
	default:
		return componentProvider
	}
}

// Only a configured, bounded identifier may become a diagnostic label. Never
// derive labels from error text or an untrusted provider response.
func (s *Service) logProviderComponent() string {
	adapter, ok := s.engine.(interface{ ProviderID() string })
	if !ok {
		return componentProvider
	}
	id := adapter.ProviderID()
	if len(id) == 0 || len(id) > 32 {
		return componentProvider
	}
	for _, c := range id {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' {
			continue
		}
		return componentProvider
	}
	return id
}

func safeCategory(category string) string {
	switch category {
	case componentProvider, statusCanceled, problemNotFound, problemIdentity, statusDisconnected, problemCoverage, "local-storage", problemTransient, problemTimeout, problemTransport, "access", problemInvalid, problemUnsupported, statusDisabled:
		return category
	default:
		return componentRetrieval
	}
}

func (s *Service) appendDiagnostic(e music.LogEntry, category string) {
	r := s.logRecorder()
	if e.Level == levelWarning || e.Level == levelError {
		key := e.Operation + "|" + e.Component + "|" + strconv.Itoa(e.HTTPStatus) + "|" + category + "|" + e.RetryAt.UTC().Format(time.RFC3339Nano)
		now := time.Now()
		r.mu.Lock()
		if last, ok := r.recent[key]; ok && now.Sub(last) < logsWindow {
			r.mu.Unlock()
			return
		}
		if len(r.recent) >= 128 {
			for k, t := range r.recent {
				if now.Sub(t) >= logsWindow {
					delete(r.recent, k)
				}
			}
			if len(r.recent) >= 128 {
				for k := range r.recent {
					delete(r.recent, k)
					break
				}
			}
		}
		r.recent[key] = now
		r.mu.Unlock()
	}
	r.recorder.Append(e)
}

func (s *Service) recordProblem(kind music.Kind, p *music.Problem, layer music.Layer, cached bool, fallback string) {
	if p == nil {
		return
	}
	s.appendDiagnostic(ProblemDiagnostic(kind, *p, layer, cached, fallback), safeCategory(p.Category))
}

// ProblemDiagnostic turns structured failure metadata into a safe diagnostic
// entry. cached describes usable content, not a cached transport failure; source
// and category names are bounded vocabulary rather than raw provider text.
func ProblemDiagnostic(kind music.Kind, p music.Problem, layer music.Layer, cached bool, fallback string) music.LogEntry {
	component := safeComponent(p.Provenance)
	if fallback != "" && fallback != componentProvider && (kind == music.LYRICS || component == componentLocal || component == componentProvider) {
		component = safeComponent(fallback)
	}
	status := p.HTTPStatus
	if status < 100 || status > 599 {
		status = 0
	}
	category := safeCategory(p.Category)
	level, message := levelWarning, "retrieval unavailable"
	switch {
	case category == statusCanceled:
		level, message = levelDebug, "retrieval canceled"
	case category == statusDisabled:
		level, message = levelInfo, "lyrics fallback disabled; primary source unavailable"
	case status == 403:
		level, message = levelError, "provider access denied"
	case status == 503 || status == 429:
		message = "provider temporarily unavailable"
	case category == problemCoverage:
		level, message = levelDebug, "requested parts not cached"
	case category == statusDisconnected || category == problemIdentity:
		message = "provider disconnected"
	case category == problemNotFound:
		level, message = levelDebug, "resource unavailable"
	}
	if component == sourceLRCLIB || kind == music.LYRICS || fallback == sourceSpotify && kind == music.TRACK {
		if status == 503 || status == 429 {
			message = "lyrics provider temporarily unavailable"
		}
	}
	if component == sourceLRCLIB && (status == 503 || status == 429) {
		message = "fallback unavailable; no cached lyrics"
		if cached {
			message = "fallback unavailable; using cached lyrics"
		}
	}
	if kind == music.LYRICS && category == problemTimeout {
		message = "lyrics request timed out; no cached lyrics"
		if cached {
			message = "lyrics request timed out; using cached lyrics"
		}
		if component == sourceLRCLIB {
			message = "fallback request timed out; no cached lyrics"
			if cached {
				message = "fallback request timed out; using cached lyrics"
			}
		}
	} else if kind == music.LYRICS && category == problemTransport {
		message = "lyrics request failed; no cached lyrics"
		if cached {
			message = "lyrics request failed; using cached lyrics"
		}
		if component == sourceLRCLIB {
			message = "fallback request failed; no cached lyrics"
			if cached {
				message = "fallback request failed; using cached lyrics"
			}
		}
	}
	return music.LogEntry{Level: level, Component: component, Operation: "get " + safeKind(kind), Message: message, HTTPStatus: status, RetryAt: p.RetryAt, Layer: layer, Cached: cached}
}

// Cached in a lyrics diagnostic means usable words (or an instrumental
// document), not merely a cached HTTP failure. Layer separately reports where
// the negative record was read.
func lyricsContentCached(c music.LyricsComponent, layer music.Layer) bool {
	return (len(c.Document.Lines) > 0 || c.Document.Instrumental) && (c.Document.Cached || layer == music.Local || layer == music.Memory)
}

func (s *Service) recordGet(kind music.Kind, r music.Result, err error) {
	if kind == music.LOGS {
		return
	}
	if err != nil {
		p := &music.Problem{Category: componentRetrieval}
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			p.Category = statusCanceled
		case errors.Is(err, music.ErrInvalidRef):
			p.Category = problemInvalid
		case errors.Is(err, music.ErrUnsupported):
			p.Category = problemUnsupported
		case errors.Is(err, ErrLibraryNotConnected):
			p.Category = statusDisconnected
		default:
			var coded interface{ HTTPStatusCode() int }
			if errors.As(err, &coded) {
				p.HTTPStatus = coded.HTTPStatusCode()
			}
			var httpErr *music.ProviderHTTPError
			if errors.As(err, &httpErr) && httpErr != nil {
				p.HTTPStatus, p.RetryAt, p.Provenance = httpErr.Status, httpErr.RetryAt, componentProvider
			}
		}
		s.recordProblem(kind, p, r.State.Layer, false, "")
		return
	}
	cached := r.State.Layer == music.Local || r.State.Layer == music.Memory
	if d, ok := r.Value.(music.LyricsDetails); ok {
		cached = lyricsContentCached(d.LyricsComponent, r.State.Layer)
	}
	if kind != music.LYRICS || r.State.State != music.Pending {
		s.recordProblem(kind, r.State.RefreshProblem, r.State.Layer, cached, "")
	}
	if d, ok := r.Value.(music.TrackDetails); ok {
		if d.Lyrics.State != music.Pending && r.Updated == nil {
			s.recordProblem(music.LYRICS, d.Lyrics.Problem, r.State.Layer, lyricsContentCached(d.Lyrics, r.State.Layer), safeComponent(d.Lyrics.Source))
		}
		s.recordProblem(music.ARTWORK, d.Artwork.Problem, r.State.Layer, cached || d.Artwork.Asset != nil, componentArtwork)
	}
	if r.State.Layer == music.Provider && r.State.RefreshProblem == nil {
		s.appendDiagnostic(ProviderDiagnostic(kind, s.logProviderComponent()), "")
	}
}

// ProviderDiagnostic describes a successful provider read. Collections use the
// library-provider label rather than claiming the playback engine supplied them.
func ProviderDiagnostic(kind music.Kind, provider string) music.LogEntry {
	component := safeComponent(provider)
	if kind == music.COLLECTION {
		component = componentProvider
	}
	return music.LogEntry{Level: levelInfo, Component: component, Operation: "get " + safeKind(kind), Message: "provider retrieval completed", Layer: music.Provider}
}

func (s *Service) getLogs(caller context.Context, id string, q music.Query) (music.Result, error) {
	if _, err := (music.Ref{Kind: music.LOGS, ID: id}).Canonical(); err != nil {
		return music.Result{}, err
	}
	if q.Policy > music.Revalidate || q.Parts & ^music.Metadata != 0 || q.Offset != 0 || q.Search != "" {
		return music.Result{}, music.ErrInvalidRef
	}
	ctx, release, err := s.metadataReadContext(caller)
	if err != nil {
		return music.Result{}, err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return music.Result{}, err
	}
	return music.Result{Value: s.logRecorder().recorder.Snapshot(), State: music.ReadState{Layer: music.Local, State: music.Ready, Parts: music.Metadata, VerifiedAt: time.Now().UTC()}}, nil
}
