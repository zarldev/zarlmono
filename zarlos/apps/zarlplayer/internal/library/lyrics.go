package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	lyricsSuccess      = "success"
	lyricsUnavailable  = "unavailable"
	lyricsTransient    = "transient"
	lyricsHTTP         = "http"
	lyricsSourceLRCLIB = "lrclib"
)

// LyricsRecord holds the last successful document and the most recent lookup status.
// CheckedAt belongs to the successful document; RetryAt controls negative/backoff reads.
type LyricsRecord struct {
	Document           music.Lyrics
	CheckedAt, RetryAt time.Time
	Outcome            string
	Status             int
	// FailureKind is "timeout" or "request" only for transient failures; empty means unknown.
	FailureKind string
}

const lyricsSchema = `CREATE TABLE IF NOT EXISTS lyrics_cache (
 account TEXT NOT NULL, track_uri TEXT NOT NULL, document BLOB,
 success_checked_at INTEGER NOT NULL DEFAULT 0,
 outcome TEXT NOT NULL CHECK(outcome IN ('success','unavailable','unsupported','transient','http')),
 http_status INTEGER NOT NULL DEFAULT 0, retry_at INTEGER NOT NULL DEFAULT 0,
 failure_kind TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(account,track_uri))`

// ensureLyricsSchema runs at Open, including for databases with pre-existing cache tables.
func (s *Store) ensureLyricsSchema(ctx context.Context) error {
	for _, table := range []struct{ name, ddl string }{
		{"lyrics_cache", lyricsSchema}, {"lyrics_source_cache", sourceLyricsSchema},
	} {
		if _, err := s.db.ExecContext(ctx, table.ddl); err != nil {
			return err
		}
		rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(`+table.name+`)`)
		if err != nil {
			return err
		}
		found := false
		err = readRows(rows, func(rows *sql.Rows) error {
			for rows.Next() {
				var cid, notNull, pk int
				var name, columnType string
				var defaultValue sql.NullString
				if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
					return err
				}
				if name == "failure_kind" {
					found = true
				}
			}
			return rows.Err()
		}) // Release the single connection before ALTER.
		if err != nil {
			return err
		}
		if !found {
			if _, err = s.db.ExecContext(ctx, `ALTER TABLE `+table.name+` ADD COLUMN failure_kind TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
	}
	return nil
}

func validLyricsFailureKind(r LyricsRecord) bool {
	if r.FailureKind != "" && r.FailureKind != "timeout" && r.FailureKind != "request" {
		return false
	}
	return r.Outcome == lyricsTransient || r.FailureKind == ""
}

func (s *Store) GetLyrics(ctx context.Context, account, uri string) (LyricsRecord, bool, error) {
	var r LyricsRecord
	if err := ctx.Err(); err != nil {
		return r, false, err
	}
	if _, err := s.db.ExecContext(ctx, lyricsSchema); err != nil {
		return r, false, err
	}
	var body []byte
	var checked, retry int64
	err := s.db.QueryRowContext(ctx, `SELECT document,success_checked_at,outcome,http_status,retry_at,failure_kind FROM lyrics_cache WHERE account=? AND track_uri=?`, account, uri).Scan(&body, &checked, &r.Outcome, &r.Status, &retry, &r.FailureKind)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	if checked != 0 {
		r.CheckedAt = time.UnixMilli(checked)
	}
	if retry != 0 {
		r.RetryAt = time.UnixMilli(retry)
	}
	invalid := len(body) == 0 && (r.Outcome == lyricsSuccess || checked != 0)
	if len(body) > 0 {
		if len(body) > 2<<20 || !utf8.Valid(body) || json.Unmarshal(body, &r.Document) != nil || !validCachedLyrics(r.Document, uri) {
			invalid = true
		}
	}
	if invalid {
		// Scan has released the QueryRow connection before any write (Store uses one connection).
		activeFailure := r.RetryAt.After(time.Now()) && (r.Outcome == lyricsUnavailable ||
			r.Outcome == lyricsHTTP && (r.Status == 429 || r.Status == 403 || r.Status == 503))
		if activeFailure {
			_, err = s.db.ExecContext(ctx, `UPDATE lyrics_cache SET document=NULL,success_checked_at=0 WHERE account=? AND track_uri=?`, account, uri)
			if err != nil {
				return LyricsRecord{}, false, err
			}
			r.Document = music.Lyrics{}
			r.CheckedAt = time.Time{}
			return r, true, nil
		}
		_, err = s.db.ExecContext(ctx, `DELETE FROM lyrics_cache WHERE account=? AND track_uri=?`, account, uri)
		if err != nil {
			return LyricsRecord{}, false, err
		}
		return LyricsRecord{}, false, nil
	}
	return r, true, nil
}

// A successful cache entry needs usable text, not merely syntactically valid JSON.
func validCachedLyrics(doc music.Lyrics, uri string) bool {
	if doc.TrackURI != uri || len(doc.Lines) == 0 || len(doc.Lines) > 2000 ||
		!utf8.ValidString(doc.TrackURI) || !utf8.ValidString(doc.Language) || !utf8.ValidString(doc.Provider) {
		return false
	}
	text := false
	const maxDurationMS = 24 * 60 * 60 * 1000
	for _, line := range doc.Lines {
		if !utf8.ValidString(line.Text) || line.StartMS < 0 || line.StartMS > maxDurationMS ||
			line.EndMS < 0 || line.EndMS > maxDurationMS || line.EndMS != 0 && line.EndMS < line.StartMS {
			return false
		}
		if strings.TrimSpace(line.Text) != "" {
			text = true
		}
	}
	return text
}

func (s *Store) PutLyrics(ctx context.Context, account, uri string, r LyricsRecord) error {
	if account == "" || uri == "" {
		return errors.New("library: empty lyrics identity")
	}
	switch r.Outcome {
	case lyricsSuccess, lyricsUnavailable, "unsupported", lyricsTransient, lyricsHTTP:
	default:
		return errors.New("library: invalid lyrics outcome")
	}
	if !validLyricsFailureKind(r) {
		return errors.New("library: invalid lyrics failure kind")
	}
	var body []byte
	var err error
	var checked int64
	if r.Outcome == lyricsSuccess {
		if r.Document.TrackURI != uri || len(r.Document.Lines) > 2000 {
			return errors.New("library: invalid lyrics document")
		}
		if !utf8.ValidString(r.Document.TrackURI) || !utf8.ValidString(r.Document.Language) || !utf8.ValidString(r.Document.Provider) {
			return errors.New("library: invalid lyrics UTF-8")
		}
		for _, line := range r.Document.Lines {
			if !utf8.ValidString(line.Text) {
				return errors.New("library: invalid lyrics UTF-8")
			}
		}
		r.Document.Cached, r.Document.RefreshError = false, ""
		body, err = json.Marshal(r.Document)
		if err != nil || len(body) > 2<<20 || !utf8.Valid(body) {
			return errors.New("library: invalid lyrics document")
		}
		if r.CheckedAt.IsZero() {
			r.CheckedAt = time.Now()
		}
		checked = r.CheckedAt.UnixMilli()
	}
	var retry int64
	if !r.RetryAt.IsZero() {
		retry = r.RetryAt.UnixMilli()
	}
	if _, err = s.db.ExecContext(ctx, lyricsSchema); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO lyrics_cache(account,track_uri,document,success_checked_at,outcome,http_status,retry_at,failure_kind)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(account,track_uri) DO UPDATE SET
 document=CASE WHEN excluded.outcome='success' THEN excluded.document ELSE lyrics_cache.document END,
 success_checked_at=CASE WHEN excluded.outcome='success' THEN excluded.success_checked_at ELSE lyrics_cache.success_checked_at END,
 outcome=excluded.outcome,http_status=excluded.http_status,retry_at=excluded.retry_at,failure_kind=excluded.failure_kind`, account, uri, body, checked, r.Outcome, r.Status, retry, r.FailureKind)
	return err
}
