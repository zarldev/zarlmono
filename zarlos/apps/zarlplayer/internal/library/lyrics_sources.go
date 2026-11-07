package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const sourceLyricsSchema = `CREATE TABLE IF NOT EXISTS lyrics_source_cache (
 account TEXT NOT NULL, track_uri TEXT NOT NULL, source TEXT NOT NULL, document BLOB,
 success_checked_at INTEGER NOT NULL DEFAULT 0,
 outcome TEXT NOT NULL CHECK(outcome IN ('success','unavailable','unsupported','transient','http')),
 http_status INTEGER NOT NULL DEFAULT 0, retry_at INTEGER NOT NULL DEFAULT 0,
 failure_kind TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(account,track_uri,source))`
const lyricsConsentSchema = `CREATE TABLE IF NOT EXISTS lyrics_fallback_settings (
 account TEXT NOT NULL, purpose TEXT NOT NULL, allowed INTEGER NOT NULL CHECK(allowed IN (0,1)),
 PRIMARY KEY(account,purpose))`

// LyricsFallbackSetting distinguishes an explicit denial from an unset preference.
func (s *Store) LyricsFallbackSetting(ctx context.Context, account string) (bool, bool, error) {
	if account == "" {
		return false, false, errors.New("library: empty account")
	}
	if _, err := s.db.ExecContext(ctx, lyricsConsentSchema); err != nil {
		return false, false, err
	}
	var allowed int
	err := s.db.QueryRowContext(ctx, `SELECT allowed FROM lyrics_fallback_settings WHERE account=? AND purpose='lrclib'`, account).Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return allowed == 1, err == nil, err
}

func (s *Store) SetLyricsFallbackSetting(ctx context.Context, account string, allow bool) error {
	if account == "" {
		return errors.New("library: empty account")
	}
	if _, err := s.db.ExecContext(ctx, lyricsConsentSchema); err != nil {
		return err
	}
	value := 0
	if allow {
		value = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO lyrics_fallback_settings(account,purpose,allowed) VALUES(?,'lrclib',?) ON CONFLICT(account,purpose) DO UPDATE SET allowed=excluded.allowed`, account, value)
	return err
}

func validSourceDocument(doc music.Lyrics, uri, source string) bool {
	if source != lyricsSourceLRCLIB || doc.Source != source || doc.TrackURI != uri || !utf8.ValidString(doc.TrackURI) || !utf8.ValidString(doc.Provider) || !utf8.ValidString(doc.Language) {
		return false
	}
	if doc.Instrumental && len(doc.Lines) == 0 {
		return true
	}
	return validCachedLyrics(doc, uri)
}

func (s *Store) GetSourceLyrics(ctx context.Context, account, uri, source string) (LyricsRecord, bool, error) {
	var r LyricsRecord
	if account == "" || uri == "" || source != lyricsSourceLRCLIB {
		return r, false, errors.New("library: invalid lyrics source identity")
	}
	if _, err := s.db.ExecContext(ctx, sourceLyricsSchema); err != nil {
		return r, false, err
	}
	var body []byte
	var checked, retry int64
	err := s.db.QueryRowContext(ctx, `SELECT document,success_checked_at,outcome,http_status,retry_at,failure_kind FROM lyrics_source_cache WHERE account=? AND track_uri=? AND source=?`, account, uri, source).Scan(&body, &checked, &r.Outcome, &r.Status, &retry, &r.FailureKind)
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
	invalid := len(body) == 0 && (checked != 0 || r.Outcome == lyricsSuccess)
	if len(body) > 0 && (len(body) > 2<<20 || !utf8.Valid(body) || json.Unmarshal(body, &r.Document) != nil || !validSourceDocument(r.Document, uri, source)) {
		invalid = true
	}
	if invalid {
		// A damaged body does not erase an independently valid rate-limit/denial.
		if r.Outcome != lyricsSuccess && time.Now().Before(r.RetryAt) {
			_, err = s.db.ExecContext(ctx, `UPDATE lyrics_source_cache SET document=NULL,success_checked_at=0 WHERE account=? AND track_uri=? AND source=?`, account, uri, source)
			r.Document, r.CheckedAt = music.Lyrics{}, time.Time{}
			return r, true, err
		}
		_, err = s.db.ExecContext(ctx, `DELETE FROM lyrics_source_cache WHERE account=? AND track_uri=? AND source=?`, account, uri, source)
		return LyricsRecord{}, false, err
	}
	return r, true, nil
}

func (s *Store) PutSourceLyrics(ctx context.Context, account, uri, source string, r LyricsRecord) error {
	if account == "" || uri == "" || source != lyricsSourceLRCLIB {
		return errors.New("library: invalid lyrics source identity")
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
	var checked int64
	if r.Outcome == lyricsSuccess {
		if !validSourceDocument(r.Document, uri, source) {
			return errors.New("library: invalid source lyrics document")
		}
		r.Document.Cached = false
		r.Document.RefreshError = ""
		var err error
		body, err = json.Marshal(r.Document)
		if err != nil || len(body) > 2<<20 {
			return errors.New("library: invalid source lyrics document")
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
	if _, err := s.db.ExecContext(ctx, sourceLyricsSchema); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO lyrics_source_cache(account,track_uri,source,document,success_checked_at,outcome,http_status,retry_at,failure_kind)
 VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(account,track_uri,source) DO UPDATE SET
 document=CASE WHEN excluded.outcome='success' THEN excluded.document ELSE lyrics_source_cache.document END,
 success_checked_at=CASE WHEN excluded.outcome='success' THEN excluded.success_checked_at ELSE lyrics_source_cache.success_checked_at END,
 outcome=excluded.outcome,http_status=excluded.http_status,retry_at=excluded.retry_at,failure_kind=excluded.failure_kind
 WHERE (excluded.outcome='success' AND (lyrics_source_cache.outcome!='success' OR excluded.success_checked_at>=lyrics_source_cache.success_checked_at))
 OR (excluded.outcome!='success' AND NOT (lyrics_source_cache.outcome='http' AND lyrics_source_cache.http_status=429 AND lyrics_source_cache.retry_at>excluded.retry_at))`, account, uri, source, body, checked, r.Outcome, r.Status, retry, r.FailureKind)
	return err
}
