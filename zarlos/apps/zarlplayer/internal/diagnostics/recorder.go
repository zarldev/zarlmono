package diagnostics

import (
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Recorder retains only bounded, structured diagnostics in memory. Callers must
// supply controlled labels, never raw errors, URLs, SDK logs or user content.
type Recorder struct {
	mu                          sync.Mutex
	entries                     []music.LogEntry
	bytes, maxEntries, maxBytes int
	sequence, dropped           uint64
}

func New(maxEntries, maxBytes int) *Recorder {
	if maxEntries < 0 {
		maxEntries = 0
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	if maxEntries > 1000 {
		maxEntries = 1000
	}
	if maxBytes > 1<<20 {
		maxBytes = 1 << 20
	}
	return &Recorder{maxEntries: maxEntries, maxBytes: maxBytes}
}

func clean(s string) string {
	var b strings.Builder
	for len(s) > 0 && b.Len() < 256 {
		r, n := utf8.DecodeRuneInString(s)
		s = s[n:]
		if r == '\x1b' { // Discard CSI/OSC escapes rather than allowing terminal control text.
			if strings.HasPrefix(s, "[") || strings.HasPrefix(s, "]") {
				s = s[1:]
				for len(s) > 0 {
					c := s[0]
					s = s[1:]
					if c >= 0x40 && c <= 0x7e || c == '\a' {
						break
					}
				}
			}
			continue
		}
		if r == utf8.RuneError || unicode.IsControl(r) {
			continue
		}
		if b.Len()+utf8.RuneLen(r) > 256 {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func size(e music.LogEntry) int {
	return 64 + len(e.Level) + len(e.Component) + len(e.Operation) + len(e.Message) + len(e.Layer)
}

func (r *Recorder) Append(e music.LogEntry) {
	if r == nil {
		return
	}
	e.Level, e.Component, e.Operation, e.Message = clean(e.Level), clean(e.Component), clean(e.Operation), clean(e.Message)
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	} else {
		e.Time = e.Time.UTC()
	}
	if !e.RetryAt.IsZero() {
		e.RetryAt = e.RetryAt.UTC()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sequence++
	e.Sequence = r.sequence
	n := size(e)
	if r.maxEntries == 0 || n > r.maxBytes {
		r.dropped++
		return
	}
	for len(r.entries) >= r.maxEntries || r.bytes+n > r.maxBytes {
		r.bytes -= size(r.entries[0])
		r.entries[0] = music.LogEntry{}
		r.entries = r.entries[1:]
		r.dropped++
	}
	r.entries = append(r.entries, e)
	r.bytes += n
}

func (r *Recorder) Snapshot() music.LogDetails {
	if r == nil {
		return music.LogDetails{Entries: []music.LogEntry{}}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return music.LogDetails{Entries: append([]music.LogEntry{}, r.entries...), Dropped: r.dropped}
}
