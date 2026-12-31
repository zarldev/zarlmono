package code

import (
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"strings"
	"sync"

	airetrieval "github.com/zarldev/zarlmono/zkit/ai/retrieval"
	"github.com/zarldev/zarlmono/zkit/cache"
)

// A workspace retains at most one complete scan. The caps cover source
// backing strings, derived fields and the number of file/chunk descriptors.
// Larger requests still run normally; they don't install a partial index.
const (
	maxRetrievalBytes  = 16 << 20
	maxRetrievalFiles  = 2048
	maxRetrievalChunks = 32768
)

type retrievalFile struct {
	unrestricted bool
	digest       [sha256.Size]byte
	display      string
	maxBytes     int
	chunks       []searchChunk
	bytes        int
}

// searchChunk never carries a query's score or role. Preserve the rendered
// preview exactly, including a possibly split UTF-8 rune and truncation note.
type searchChunk struct {
	chunk                       retrieveCodeChunk
	path, name, signature, text string
}

// RetrievalCacheStats reports cumulative, content-free counters for a workspace.
// Hits and Misses count verified file lookups, including work done by scans
// that later abort. A miss includes a file whose cached inputs no longer match.
// Invalidations count entries replaced or dropped by a successful refresh, not
// entries released by Close. Fallbacks count authorized scans that don't install
// a snapshot (e.g., external root, incomplete, canceled, failed or superseded).
type RetrievalCacheStats struct {
	Hits, Misses, Invalidations, Fallbacks uint64
}

type retrievalCacheMetrics struct {
	mu    sync.Mutex
	stats RetrievalCacheStats
}

func (m *retrievalCacheMetrics) record(stats RetrievalCacheStats) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Hits += stats.Hits
	m.stats.Misses += stats.Misses
	m.stats.Invalidations += stats.Invalidations
	m.stats.Fallbacks += stats.Fallbacks
}

// The scan owns the admission budget. Zkit's memory cache handles reads and
// atomic replacement; the tool never holds a lock while parsing or scoring.
// With no store, the same preparation and scoring run without caching.
type retrievalScan struct {
	unrestricted  bool
	store         cache.Reader[string, retrievalFile]
	next          map[string]retrievalFile
	bytes, chunks int
	stats         RetrievalCacheStats
}

// This is called only after the ordinary scope, stat and read checks. A path,
// modification time or line-derived symbol ID cannot establish freshness.
func (s *retrievalScan) prepare(ctx context.Context, abs, display string, data []byte, maxBytes int) ([]searchChunk, error) {
	var file retrievalFile
	var digest [sha256.Size]byte
	hit := false
	if s.store != nil {
		digest = sha256.Sum256(data)
		var err error
		file, err = s.store.Get(ctx, abs)
		if err != nil && !errors.Is(err, cache.ErrNotFound) {
			return nil, err
		}
		hit = err == nil && file.unrestricted == s.unrestricted && file.digest == digest && file.display == display && file.maxBytes == maxBytes
		if hit {
			s.stats.Hits++
		} else {
			s.stats.Misses++
		}
	}
	if !hit {
		// The parser recipe is fixed: default Go syntax, generated files skipped.
		doc := airetrieval.SourceDocument{
			ID:   airetrieval.DocumentID(display),
			Path: display,
			Text: string(data),
			Ext:  strings.TrimPrefix(filepath.Ext(display), "."),
		}
		decls, err := (airetrieval.SyntaxChunker{}).ChunkSource(ctx, []airetrieval.SourceDocument{doc})
		if err != nil {
			return nil, err
		}
		file = retrievalFile{
			unrestricted: s.unrestricted,
			digest:       digest, display: display, maxBytes: maxBytes,
			bytes:  len(abs) + len(display) + len(data),
			chunks: make([]searchChunk, len(decls)),
		}
		path := strings.ToLower(display)
		file.bytes += len(path)
		for i, decl := range decls {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			chunk := buildRetrieveCodeChunk(decl, maxBytes)
			entry := searchChunk{
				chunk:     chunk,
				path:      path,
				signature: strings.ToLower(chunk.Name + " " + chunk.Receiver + " " + string(chunk.Kind)),
				text:      strings.ToLower(chunk.Text),
			}
			// Go identifiers contain no spaces. Share the normalized name
			// with the signature instead of lowercasing and storing it twice.
			entry.name, _, _ = strings.Cut(entry.signature, " ")
			file.bytes += len(chunk.ID) + len(chunk.Name) + len(chunk.Receiver) + len(entry.signature) + len(entry.text)
			if chunk.Truncated {
				file.bytes += len(chunk.Text)
			}
			file.chunks[i] = entry
		}
	}
	if s.next == nil {
		return file.chunks, nil
	}
	s.bytes += file.bytes
	s.chunks += len(file.chunks)
	if s.bytes > maxRetrievalBytes || s.chunks > maxRetrievalChunks || len(s.next) >= maxRetrievalFiles {
		s.next = nil
	} else {
		s.next[abs] = file
	}
	return file.chunks, nil
}
