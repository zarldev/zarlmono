package diagnostics_test

import (
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/diagnostics"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestBoundedSnapshotAndCopies(t *testing.T) {
	r := diagnostics.New(2, 1<<20)
	for _, m := range []string{"one", "two", "three"} {
		r.Append(music.LogEntry{Message: m})
	}
	s := r.Snapshot()
	if s.Dropped != 1 || len(s.Entries) != 2 || s.Entries[0].Sequence != 2 || s.Entries[1].Message != "three" {
		t.Fatalf("snapshot: %+v", s)
	}
	s.Entries[0].Message = "changed"
	if r.Snapshot().Entries[0].Message != "two" {
		t.Fatal("snapshot aliases recorder")
	}
	r = diagnostics.New(100, 140)
	for range 10 {
		r.Append(music.LogEntry{Message: strings.Repeat("x", 100)})
	}
	if len(r.Snapshot().Entries) > 1 || r.Snapshot().Dropped == 0 {
		t.Fatalf("byte bound: %+v", r.Snapshot())
	}
}

func TestCleanUnicodeAndConcurrentAppend(t *testing.T) {
	r := diagnostics.New(1000, 1<<20)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				r.Append(music.LogEntry{Message: " \x1b[31m" + strings.Repeat("界", 100) + "\n"})
			}
		}()
	}
	wg.Wait()
	s := r.Snapshot()
	if len(s.Entries) != 1000 || s.Dropped != 1000 || s.Entries[0].Sequence != 1001 {
		t.Fatalf("ring: %d %d", len(s.Entries), s.Dropped)
	}
	for _, e := range s.Entries {
		if len(e.Message) > 256 || !utf8.ValidString(e.Message) || strings.Contains(e.Message, "\x1b") || strings.Contains(e.Message, "\n") {
			t.Fatalf("not clean: %q", e.Message)
		}
	}
}
