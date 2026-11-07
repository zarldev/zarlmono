package library

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const lyricsPreferencesSchema = `CREATE TABLE IF NOT EXISTS lyrics_preferences (
 account TEXT NOT NULL, track_uri TEXT NOT NULL, source TEXT NOT NULL,
 offset_ms INTEGER NOT NULL CHECK(offset_ms BETWEEN -5000 AND 5000),
 updated_at INTEGER NOT NULL,
 PRIMARY KEY(account,track_uri,source))`

func validLyricsPreferenceKey(account, uri, source string) bool {
	for _, key := range []string{account, uri, source} {
		if len(key) == 0 || len(key) > 1024 || !utf8.ValidString(key) || strings.IndexFunc(key, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
			return false
		}
	}
	return len(source) <= 64
}

// GetLyricsOffset returns the independent local preference, including explicit zero.
func (s *Store) GetLyricsOffset(ctx context.Context, account, uri, source string) (int64, bool, error) {
	if !validLyricsPreferenceKey(account, uri, source) {
		return 0, false, errors.New("library: invalid lyrics preference identity")
	}
	if _, err := s.db.ExecContext(ctx, lyricsPreferencesSchema); err != nil {
		return 0, false, err
	}
	var offset int64
	err := s.db.QueryRowContext(ctx, `SELECT offset_ms FROM lyrics_preferences WHERE account=? AND track_uri=? AND source=?`, account, uri, source).Scan(&offset)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return offset, err == nil, err
}

// PutLyricsOffset persists a user adjustment separately from provider lyric records.
func (s *Store) PutLyricsOffset(ctx context.Context, account, uri, source string, offsetMS int64) error {
	if !validLyricsPreferenceKey(account, uri, source) || offsetMS < -5000 || offsetMS > 5000 {
		return errors.New("library: invalid lyrics offset")
	}
	if _, err := s.db.ExecContext(ctx, lyricsPreferencesSchema); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO lyrics_preferences(account,track_uri,source,offset_ms,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(account,track_uri,source) DO UPDATE SET offset_ms=excluded.offset_ms,updated_at=excluded.updated_at`, account, uri, source, offsetMS, time.Now().UnixMilli())
	return err
}
