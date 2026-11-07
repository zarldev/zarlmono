package library_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLyricsFailureKindMigratesOldCaches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		`CREATE TABLE lyrics_cache (account TEXT NOT NULL, track_uri TEXT NOT NULL, document BLOB, success_checked_at INTEGER NOT NULL DEFAULT 0, outcome TEXT NOT NULL, http_status INTEGER NOT NULL DEFAULT 0, retry_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(account,track_uri))`,
		`CREATE TABLE lyrics_source_cache (account TEXT NOT NULL, track_uri TEXT NOT NULL, source TEXT NOT NULL, document BLOB, success_checked_at INTEGER NOT NULL DEFAULT 0, outcome TEXT NOT NULL, http_status INTEGER NOT NULL DEFAULT 0, retry_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(account,track_uri,source))`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	uri := "spotify:track:legacy"
	retry := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	checked := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	body := []byte(`{"TrackURI":"spotify:track:legacy","Source":"lrclib","Lines":[{"Text":"hello"}]}`)
	if _, err := db.Exec(`INSERT INTO lyrics_cache(account,track_uri,outcome,http_status,retry_at) VALUES(?,?,?,?,?)`, "a", uri, "http", 403, retry.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO lyrics_source_cache(account,track_uri,source,document,success_checked_at,outcome,http_status,retry_at) VALUES(?,?,?,?,?,?,?,?)`, "a", uri, "lrclib", body, checked.UnixMilli(), "http", 503, retry.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO lyrics_cache(account,track_uri,outcome,retry_at) VALUES(?,?,?,?)`, "a", "old-transient", "transient", retry.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	native, found, err := s.GetLyrics(ctx, "a", uri)
	if err != nil || !found || native.Outcome != "http" || native.Status != 403 || !native.RetryAt.Equal(retry) || native.FailureKind != "" {
		t.Fatalf("native: %+v %v %v", native, found, err)
	}
	source, found, err := s.GetSourceLyrics(ctx, "a", uri, "lrclib")
	if err != nil || !found || source.Status != 503 || !source.RetryAt.Equal(retry) || !source.CheckedAt.Equal(checked) || source.Document.Lines[0].Text != "hello" || source.FailureKind != "" {
		t.Fatalf("source: %+v %v %v", source, found, err)
	}
	old, found, err := s.GetLyrics(ctx, "a", "old-transient")
	if err != nil || !found || old.FailureKind != "" || old.Outcome != "transient" {
		t.Fatalf("old transient: %+v %v %v", old, found, err)
	}
	// Opening a migrated database a second time must not alter its rows.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	source, found, err = s.GetSourceLyrics(ctx, "a", uri, "lrclib")
	if err != nil || !found || source.Document.Lines[0].Text != "hello" || source.Status != 503 {
		t.Fatalf("reopened: %+v %v %v", source, found, err)
	}
}

func TestLyricsFailureKindRoundtripAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	uri := "spotify:track:failurekind"
	checked := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	retry := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	for _, source := range []string{"", "lrclib"} {
		put := func(r library.LyricsRecord) error {
			if source == "" {
				return s.PutLyrics(ctx, "a", uri, r)
			}
			return s.PutSourceLyrics(ctx, "a", uri, source, r)
		}
		get := func() library.LyricsRecord {
			var r library.LyricsRecord
			var found bool
			var err error
			if source == "" {
				r, found, err = s.GetLyrics(ctx, "a", uri)
			} else {
				r, found, err = s.GetSourceLyrics(ctx, "a", uri, source)
			}
			if err != nil || !found {
				t.Fatalf("get %s: %+v %v %v", source, r, found, err)
			}
			return r
		}
		doc := music.Lyrics{TrackURI: uri, Source: source, Lines: []music.LyricLine{{Text: "preserve"}}}
		if err := put(library.LyricsRecord{Document: doc, CheckedAt: checked, Outcome: "success"}); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"timeout", "request"} {
			if err := put(library.LyricsRecord{Outcome: "transient", FailureKind: kind, RetryAt: retry}); err != nil {
				t.Fatal(err)
			}
			if got := get(); got.FailureKind != kind || got.Outcome != "transient" || !got.RetryAt.Equal(retry) || !got.CheckedAt.Equal(checked) || got.Document.Lines[0].Text != "preserve" {
				t.Fatalf("%s %s: %+v", source, kind, got)
			}
		}
		for _, bad := range []library.LyricsRecord{{Outcome: "transient", FailureKind: "raw network error secret"}, {Outcome: "http", Status: 503, FailureKind: "timeout"}} {
			if err := put(bad); err == nil {
				t.Fatalf("accepted invalid kind: %+v", bad)
			}
		}
		if got := get(); got.FailureKind != "request" {
			t.Fatalf("invalid write changed row: %+v", got)
		}
		if err := put(library.LyricsRecord{Outcome: "http", Status: 503, RetryAt: retry}); err != nil {
			t.Fatal(err)
		}
		if got := get(); got.FailureKind != "" || got.Status != 503 || got.Document.Lines[0].Text != "preserve" {
			t.Fatalf("503: %+v", got)
		}
		if err := put(library.LyricsRecord{Outcome: "transient", FailureKind: "timeout", RetryAt: retry}); err != nil {
			t.Fatal(err)
		}
		if err := put(library.LyricsRecord{Document: doc, Outcome: "success"}); err != nil {
			t.Fatal(err)
		}
		if got := get(); got.FailureKind != "" || got.Outcome != "success" {
			t.Fatalf("success: %+v", got)
		}
		if source == "lrclib" {
			longRetry := retry.Add(time.Hour)
			if err := put(library.LyricsRecord{Outcome: "http", Status: 429, RetryAt: longRetry}); err != nil {
				t.Fatal(err)
			}
			if err := put(library.LyricsRecord{Outcome: "transient", FailureKind: "request", RetryAt: retry}); err != nil {
				t.Fatal(err)
			}
			if got := get(); got.Outcome != "http" || got.Status != 429 || !got.RetryAt.Equal(longRetry) || got.FailureKind != "" {
				t.Fatalf("429 guard: %+v", got)
			}
		}
	}
}
