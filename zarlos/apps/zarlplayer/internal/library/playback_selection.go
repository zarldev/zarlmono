package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const playbackSelectionSchema = `CREATE TABLE IF NOT EXISTS playback_selections (account TEXT PRIMARY KEY NOT NULL, version INTEGER NOT NULL, played_at INTEGER NOT NULL, payload BLOB NOT NULL)`

var ErrInvalidPlaybackSelection = errors.New("library: invalid playback selection")

func (s *Store) ensurePlaybackSelection(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, playbackSelectionSchema)
	return err
}

// The repository checks a bounded opaque identity. The configured music
// provider, not SQLite, owns validation of its identifier format.
func validSelectionRef(id string) bool {
	return validSelectionString(id, 1024) && strings.Contains(id, ":") && strings.IndexFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

func validSelectionString(v string, limit int) bool { return len(v) <= limit && utf8.ValidString(v) }

func validPlaybackSelection(p music.PlaybackSelection) bool {
	if p.PlayedAt.IsZero() || len(p.Tracks) == 0 || len(p.Tracks) > 1000 || p.Index < 0 || p.Index >= len(p.Tracks) || !validSelectionRef(p.TrackURI) || p.Tracks[p.Index].URI != p.TrackURI || !validSelectionString(p.ContextID, 4096) || !validSelectionString(p.ContextName, 4096) {
		return false
	}
	for _, t := range p.Tracks {
		if !validSelectionRef(t.URI) || len(t.Artists) > 512 {
			return false
		}
		for _, v := range []string{t.URI, t.Title, t.Artist, t.Album, t.AlbumURI, t.Label, t.Released, t.ImageURL} {
			if !validSelectionString(v, 4096) {
				return false
			}
		}
		for _, a := range t.Artists {
			if !validSelectionString(a.URI, 4096) || !validSelectionString(a.Name, 4096) {
				return false
			}
		}
	}
	return true
}

// PutPlaybackSelection atomically replaces only an older selection for this account.
func (s *Store) PutPlaybackSelection(ctx context.Context, account string, p music.PlaybackSelection) error {
	if !validSelectionString(account, 512) || account == "" || !validPlaybackSelection(p) {
		return ErrInvalidPlaybackSelection
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(data) > 2<<20 {
		return ErrInvalidPlaybackSelection
	}
	if err = s.ensurePlaybackSelection(ctx); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO playback_selections(account,version,played_at,payload) VALUES(?,1,?,?) ON CONFLICT(account) DO UPDATE SET version=excluded.version,played_at=excluded.played_at,payload=excluded.payload WHERE playback_selections.played_at < excluded.played_at`, account, p.PlayedAt.UnixNano(), data)
	return err
}

// GetPlaybackSelection distinguishes a missing row from a saved, invalid snapshot.
func (s *Store) GetPlaybackSelection(ctx context.Context, account string) (music.PlaybackSelection, bool, error) {
	if account == "" || !validSelectionString(account, 512) {
		return music.PlaybackSelection{}, false, ErrInvalidPlaybackSelection
	}
	if err := s.ensurePlaybackSelection(ctx); err != nil {
		return music.PlaybackSelection{}, false, err
	}
	var version int
	var played int64
	var data []byte
	err := s.db.QueryRowContext(ctx, `SELECT version,played_at,payload FROM playback_selections WHERE account=?`, account).Scan(&version, &played, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return music.PlaybackSelection{}, false, nil
	}
	if err != nil {
		return music.PlaybackSelection{}, false, err
	}
	if version != 1 || len(data) > 2<<20 {
		return music.PlaybackSelection{}, false, errors.New("library: unsupported playback selection")
	}
	var p music.PlaybackSelection
	if err = json.Unmarshal(data, &p); err != nil || !validPlaybackSelection(p) || p.PlayedAt.UnixNano() != played {
		return music.PlaybackSelection{}, false, errors.New("library: corrupt playback selection")
	}
	return p.Clone(), true, nil
}
