package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

var ErrNotFound = errors.New("library: playlist not found")

// Store owns the player library database. A single connection serializes snapshot
// transactions and keeps per-connection SQLite pragmas consistent.
type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("library: empty database path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("library: create directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("library: create database: %w", err)
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	for _, statement := range []string{
		`PRAGMA busy_timeout=5000`,
		`PRAGMA journal_mode=WAL`,
		`CREATE TABLE IF NOT EXISTS playlists (
   account TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL,
   description TEXT NOT NULL, version TEXT NOT NULL,
   fetched_at INTEGER NOT NULL, next_check INTEGER NOT NULL,
   PRIMARY KEY (account,id))`,
		`CREATE TABLE IF NOT EXISTS tracks (
   account TEXT NOT NULL, playlist_id TEXT NOT NULL, position INTEGER NOT NULL,
   uri TEXT NOT NULL, title TEXT NOT NULL, artist TEXT NOT NULL,
   album TEXT NOT NULL, image_url TEXT NOT NULL, duration_ms INTEGER NOT NULL,
   added_at INTEGER NOT NULL DEFAULT 0,
   label TEXT NOT NULL DEFAULT '', released TEXT NOT NULL DEFAULT '',
   PRIMARY KEY (account,playlist_id,position))`,
		`CREATE TABLE IF NOT EXISTS policies (
   account TEXT NOT NULL, id TEXT NOT NULL, weekly INTEGER NOT NULL,
   PRIMARY KEY (account,id))`,
	} {
		if _, err = db.ExecContext(context.Background(), statement); err != nil {
			return nil, errors.Join(fmt.Errorf("library: initialize: %w", err), db.Close())
		}
	}
	// Add missing columns without discarding existing cached playlist entries.
	rows, err := db.QueryContext(context.Background(), `PRAGMA table_info(tracks)`)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("library: inspect tracks: %w", err), db.Close())
	}
	columns := make(map[string]bool)
	err = readRows(rows, func(rows *sql.Rows) error {
		for rows.Next() {
			var cid, notNull, pk int
			var name, columnType string
			var defaultValue sql.NullString
			if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
				return err
			}
			columns[name] = true
		}
		return rows.Err()
	})
	if err != nil {
		return nil, errors.Join(fmt.Errorf("library: inspect tracks: %w", err), db.Close())
	}
	for _, column := range []struct{ name, definition string }{
		{"added_at", "INTEGER NOT NULL DEFAULT 0"},
		{"label", "TEXT NOT NULL DEFAULT ''"},
		{"released", "TEXT NOT NULL DEFAULT ''"},
	} {
		if columns[column.name] {
			continue
		}
		if _, err = db.ExecContext(context.Background(), `ALTER TABLE tracks ADD COLUMN `+column.name+` `+column.definition); err != nil {
			return nil, errors.Join(fmt.Errorf("library: migrate tracks: %w", err), db.Close())
		}
	}
	s := &Store{db: db}
	if err := s.migrateCatalogImage(context.Background()); err != nil {
		return nil, errors.Join(fmt.Errorf("library: initialize catalog: %w", err), db.Close())
	}
	if err := s.ensureLyricsSchema(context.Background()); err != nil {
		return nil, errors.Join(fmt.Errorf("library: initialize lyrics: %w", err), db.Close())
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) List(ctx context.Context, account string) ([]music.Playlist, error) {
	return withTransactionValue(ctx, s.db, &sql.TxOptions{ReadOnly: true}, func(tx *sql.Tx) ([]music.Playlist, error) {
		var err error
		rows, err := tx.QueryContext(ctx, `SELECT id,name,description,version,fetched_at,next_check FROM playlists WHERE account=? ORDER BY name,id`, account)
		if err != nil {
			return nil, err
		}
		var out []music.Playlist
		err = readRows(rows, func(rows *sql.Rows) error {
			for rows.Next() {
				var p music.Playlist
				var fetched, next int64
				if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.Version, &fetched, &next); err != nil {
					return err
				}
				p.FetchedAt = time.Unix(0, fetched).UTC()
				p.NextCheck = time.Unix(0, next).UTC()
				p.Cached = true
				out = append(out, p)
			}
			return rows.Err()
		})
		if err != nil {
			return nil, err
		}
		for i := range out {
			out[i].Tracks, err = readTracks(ctx, tx, account, out[i].ID)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	})
}

func (s *Store) Get(ctx context.Context, account, id string) (music.Playlist, error) {
	return withTransactionValue(ctx, s.db, &sql.TxOptions{ReadOnly: true}, func(tx *sql.Tx) (music.Playlist, error) {
		var err error
		var p music.Playlist
		var fetched, next int64
		err = tx.QueryRowContext(ctx, `SELECT id,name,description,version,fetched_at,next_check FROM playlists WHERE account=? AND id=?`, account, id).Scan(&p.ID, &p.Name, &p.Description, &p.Version, &fetched, &next)
		if errors.Is(err, sql.ErrNoRows) {
			return music.Playlist{}, ErrNotFound
		}
		if err != nil {
			return music.Playlist{}, err
		}
		p.FetchedAt = time.Unix(0, fetched).UTC()
		p.NextCheck = time.Unix(0, next).UTC()
		p.Cached = true
		p.Tracks, err = readTracks(ctx, tx, account, id)
		if err != nil {
			return music.Playlist{}, err
		}
		for _, track := range p.Tracks {
			if track.ImageURL != "" {
				p.ImageURL = track.ImageURL
				break
			}
		}
		return p, nil
	})
}

func readTracks(ctx context.Context, tx *sql.Tx, account, id string) ([]music.Track, error) {
	rows, err := tx.QueryContext(ctx, `SELECT uri,title,artist,album,image_url,duration_ms,added_at,label,released FROM tracks WHERE account=? AND playlist_id=? ORDER BY position`, account, id)
	if err != nil {
		return nil, err
	}
	var tracks []music.Track
	err = readRows(rows, func(rows *sql.Rows) error {
		for rows.Next() {
			var t music.Track
			var addedMS int64
			if err := rows.Scan(&t.URI, &t.Title, &t.Artist, &t.Album, &t.ImageURL, &t.DurationMS, &addedMS, &t.Label, &t.Released); err != nil {
				return err
			}
			if addedMS != 0 {
				t.AddedAt = time.UnixMilli(addedMS).UTC()
			}
			tracks = append(tracks, t)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return tracks, nil
}

func (s *Store) Put(ctx context.Context, account string, p music.Playlist) error {
	if p.ID == "" {
		return errors.New("library: empty playlist ID")
	}
	return s.withTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		if p.FetchedAt.IsZero() {
			p.FetchedAt = time.Now().UTC()
		}
		if p.NextCheck.IsZero() {
			var weekly int
			err = tx.QueryRowContext(ctx, `SELECT weekly FROM policies WHERE account=? AND id=?`, account, p.ID).Scan(&weekly)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			interval := defaultContextInterval(p.ID)
			if weekly != 0 {
				interval = 7 * 24 * time.Hour
			}
			p.NextCheck = p.FetchedAt.Add(interval)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO playlists(account,id,name,description,version,fetched_at,next_check) VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(account,id) DO UPDATE SET name=excluded.name,description=excluded.description,version=excluded.version,fetched_at=excluded.fetched_at,next_check=excluded.next_check`, account, p.ID, p.Name, p.Description, p.Version, p.FetchedAt.UnixNano(), p.NextCheck.UnixNano())
		if err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO tracks(account,playlist_id,position,uri,title,artist,album,image_url,duration_ms,added_at,label,released) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(account,playlist_id,position) DO UPDATE SET
 uri=excluded.uri,title=excluded.title,artist=excluded.artist,album=excluded.album,
 image_url=excluded.image_url,duration_ms=excluded.duration_ms,added_at=excluded.added_at,
 label=excluded.label,released=excluded.released
 WHERE tracks.uri IS NOT excluded.uri OR tracks.title IS NOT excluded.title
 OR tracks.artist IS NOT excluded.artist OR tracks.album IS NOT excluded.album
 OR tracks.image_url IS NOT excluded.image_url OR tracks.duration_ms IS NOT excluded.duration_ms
 OR tracks.added_at IS NOT excluded.added_at OR tracks.label IS NOT excluded.label
 OR tracks.released IS NOT excluded.released`)
		if err != nil {
			return err
		}
		err = func() (err error) {
			defer func() { err = errors.Join(err, stmt.Close()) }()
			for i, t := range p.Tracks {
				// Store Unix milliseconds; SQL zero is reserved for an unknown date.
				var addedMS int64
				if !t.AddedAt.IsZero() {
					addedMS = t.AddedAt.UnixMilli()
				}
				if _, err := stmt.ExecContext(ctx, account, p.ID, i, t.URI, t.Title, t.Artist, t.Album, t.ImageURL, t.DurationMS, addedMS, t.Label, t.Released); err != nil {
					return err
				}
			}
			return nil
		}()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM tracks WHERE account=? AND playlist_id=? AND position>=?`, account, p.ID, len(p.Tracks)); err != nil {
			return err
		}
		if err = putTrackMetadataTx(ctx, tx, account, p.Tracks, p.FetchedAt, true); err != nil {
			return err
		}
		return nil
	})
}

// MarkWeekly explicitly selects the seven-day refresh policy for this account and
// playlist; false restores the context's default interval, including existing data.
func (s *Store) MarkWeekly(ctx context.Context, account, id string, weekly bool) error {
	if id == "" {
		return errors.New("library: empty playlist ID")
	}
	return s.withTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		flag := 0
		interval := defaultContextInterval(id)
		if weekly {
			flag = 1
			interval = 7 * 24 * time.Hour
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO policies(account,id,weekly) VALUES(?,?,?) ON CONFLICT(account,id) DO UPDATE SET weekly=excluded.weekly`, account, id, flag); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE playlists SET next_check=fetched_at+? WHERE account=? AND id=?`, int64(interval), account, id); err != nil {
			return err
		}
		return nil
	})
}

// Touch records a successful unchanged-version check without rewriting item rows.
func (s *Store) Touch(ctx context.Context, account, id string, at time.Time) error {
	return s.withTransaction(ctx, func(tx *sql.Tx) error {
		var weekly int
		var err error
		err = tx.QueryRowContext(ctx, `SELECT weekly FROM policies WHERE account=? AND id=?`, account, id).Scan(&weekly)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		interval := defaultContextInterval(id)
		if weekly != 0 {
			interval = 7 * 24 * time.Hour
		}
		result, err := tx.ExecContext(ctx, `UPDATE playlists SET fetched_at=?,next_check=? WHERE account=? AND id=?`, at.UnixNano(), at.Add(interval).UnixNano(), account, id)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// withTransaction commits successful work and retains unexpected rollback errors.
func (s *Store) withTransaction(ctx context.Context, apply func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	operationErr := apply(tx)
	if operationErr == nil {
		operationErr = tx.Commit()
	}
	rollbackErr := tx.Rollback()
	if errors.Is(rollbackErr, sql.ErrTxDone) {
		rollbackErr = nil
	}
	return errors.Join(operationErr, rollbackErr)
}

// errRollbackOnly preserves a successful absent snapshot without committing migrations.
var errRollbackOnly = errors.New("library: rollback-only snapshot")

// withTransactionValue returns no partial snapshot when apply or finalization fails.
func withTransactionValue[T any](ctx context.Context, db *sql.DB, options *sql.TxOptions, apply func(*sql.Tx) (T, error)) (T, error) {
	var zero T
	tx, err := db.BeginTx(ctx, options)
	if err != nil {
		return zero, err
	}
	value, operationErr := apply(tx)
	if operationErr == nil {
		operationErr = tx.Commit()
	}
	rollbackErr := tx.Rollback()
	if errors.Is(operationErr, errRollbackOnly) {
		operationErr = nil
	}
	if errors.Is(rollbackErr, sql.ErrTxDone) {
		rollbackErr = nil
	}
	if err := errors.Join(operationErr, rollbackErr); err != nil {
		return zero, err
	}
	return value, nil
}
