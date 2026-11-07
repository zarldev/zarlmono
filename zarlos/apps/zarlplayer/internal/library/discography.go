package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func (s *Store) ensureArtistCatalog(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS artist_catalog (account TEXT NOT NULL, artist TEXT NOT NULL, items TEXT NOT NULL, checked_at INTEGER NOT NULL, PRIMARY KEY(account,artist))`,
		`CREATE TABLE IF NOT EXISTS artist_catalog_state (account TEXT NOT NULL, artist TEXT NOT NULL, checked_at INTEGER NOT NULL, PRIMARY KEY(account,artist))`,
		`CREATE TABLE IF NOT EXISTS artist_catalog_items (account TEXT NOT NULL, artist TEXT NOT NULL, album_id TEXT NOT NULL, payload TEXT NOT NULL, position INTEGER NOT NULL, PRIMARY KEY(account,artist,album_id))`,
	} {
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	return nil
}

// migrateArtistCatalog imports a legacy snapshot atomically, leaving the old table intact.
func migrateArtistCatalog(ctx context.Context, tx *sql.Tx, account, artist string) error {
	var exists int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM artist_catalog_state WHERE account=? AND artist=?`, account, artist).Scan(&exists)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var raw string
	var stamp int64
	err = tx.QueryRowContext(ctx, `SELECT items,checked_at FROM artist_catalog WHERE account=? AND artist=?`, account, artist).Scan(&raw, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var items []music.SavedItem
	if err = json.Unmarshal([]byte(raw), &items); err != nil {
		return err
	}
	if err = putArtistRows(ctx, tx, account, artist, items, stamp); err != nil {
		return err
	}
	return nil
}

func putArtistRows(ctx context.Context, tx *sql.Tx, account, artist string, items []music.SavedItem, stamp int64) error {
	seen := make(map[string]bool, len(items))
	for pos, item := range items {
		if item.ID == "" || seen[item.ID] {
			return fmt.Errorf("library: invalid or duplicate artist album ID %q", item.ID)
		}
		seen[item.ID] = true
		raw, err := json.Marshal(item)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO artist_catalog_items(account,artist,album_id,payload,position) VALUES(?,?,?,?,?) ON CONFLICT(account,artist,album_id) DO UPDATE SET payload=excluded.payload,position=excluded.position WHERE payload<>excluded.payload OR position<>excluded.position`, account, artist, item.ID, string(raw), pos)
		if err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT album_id FROM artist_catalog_items WHERE account=? AND artist=?`, account, artist)
	if err != nil {
		return err
	}
	var removed []string
	err = readRows(rows, func(rows *sql.Rows) error {
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			if !seen[id] {
				removed = append(removed, id)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	for _, id := range removed {
		if _, err = tx.ExecContext(ctx, `DELETE FROM artist_catalog_items WHERE account=? AND artist=? AND album_id=?`, account, artist, id); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO artist_catalog_state(account,artist,checked_at) VALUES(?,?,?) ON CONFLICT(account,artist) DO UPDATE SET checked_at=excluded.checked_at WHERE excluded.checked_at>=artist_catalog_state.checked_at`, account, artist, stamp)
	return err
}

// ArtistCatalog returns a complete verified snapshot, including a verified empty result.
func (s *Store) ArtistCatalog(ctx context.Context, account, artistURI string) ([]music.SavedItem, time.Time, bool, error) {
	if err := s.ensureArtistCatalog(ctx); err != nil {
		return nil, time.Time{}, false, err
	}
	result, err := withTransactionValue(ctx, s.db, nil, func(tx *sql.Tx) (struct {
		items   []music.SavedItem
		checked time.Time
		found   bool
	}, error) {
		var empty struct {
			items   []music.SavedItem
			checked time.Time
			found   bool
		}
		var err error
		if err = migrateArtistCatalog(ctx, tx, account, artistURI); err != nil {
			return empty, err
		}
		var stamp int64
		err = tx.QueryRowContext(ctx, `SELECT checked_at FROM artist_catalog_state WHERE account=? AND artist=?`, account, artistURI).Scan(&stamp)
		if errors.Is(err, sql.ErrNoRows) {
			return empty, errRollbackOnly
		}
		if err != nil {
			return empty, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT payload FROM artist_catalog_items WHERE account=? AND artist=? ORDER BY position`, account, artistURI)
		if err != nil {
			return empty, err
		}
		items := []music.SavedItem{}
		err = readRows(rows, func(rows *sql.Rows) error {
			for rows.Next() {
				var raw string
				if err := rows.Scan(&raw); err != nil {
					return err
				}
				var item music.SavedItem
				if err := json.Unmarshal([]byte(raw), &item); err != nil {
					return err
				}
				items = append(items, item)
			}
			return rows.Err()
		})
		if err != nil {
			return empty, err
		}
		return struct {
			items   []music.SavedItem
			checked time.Time
			found   bool
		}{items, time.Unix(0, stamp).UTC(), true}, nil
	})
	if err != nil {
		return nil, time.Time{}, false, err
	}
	return result.items, result.checked, result.found, nil
}

// PutArtistCatalog applies only changed membership rows and commits the check atomically.
func (s *Store) PutArtistCatalog(ctx context.Context, account, artistURI string, items []music.SavedItem, checked time.Time) error {
	if account == "" || artistURI == "" || checked.IsZero() {
		return errors.New("library: invalid artist catalog identity or check time")
	}
	if err := s.ensureArtistCatalog(ctx); err != nil {
		return err
	}
	return s.withTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		if err = migrateArtistCatalog(ctx, tx, account, artistURI); err != nil {
			return err
		}
		stamp := checked.UnixNano()
		var existing int64
		err = tx.QueryRowContext(ctx, `SELECT checked_at FROM artist_catalog_state WHERE account=? AND artist=?`, account, artistURI).Scan(&existing)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && stamp < existing {
			return nil
		}
		if err = putArtistRows(ctx, tx, account, artistURI, items, stamp); err != nil {
			return err
		}
		return nil
	})
}
