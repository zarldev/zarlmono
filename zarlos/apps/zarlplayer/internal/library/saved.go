package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func savedKind(kind string) error {
	if kind != "artists" && kind != "albums" {
		return fmt.Errorf("invalid saved collection kind %q", kind)
	}
	return nil
}

// Serialize schema inspection and migration across concurrent saved catalog readers.
var savedSchemaMu sync.Mutex

func (s *Store) ensureSaved(ctx context.Context) error {
	savedSchemaMu.Lock()
	defer savedSchemaMu.Unlock()
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS saved_items (account TEXT NOT NULL, kind TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL, artist TEXT NOT NULL, artist_ids TEXT NOT NULL, added_at INTEGER NOT NULL, position INTEGER NOT NULL, image_url TEXT NOT NULL DEFAULT '', PRIMARY KEY(account,kind,id))`,
		`CREATE TABLE IF NOT EXISTS saved_state (account TEXT NOT NULL, kind TEXT NOT NULL, checked_at INTEGER NOT NULL, PRIMARY KEY(account,kind))`,
	} {
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(saved_items)`)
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
			if name == "image_url" {
				found = true
			}
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	if !found {
		_, err = s.db.ExecContext(ctx, `ALTER TABLE saved_items ADD COLUMN image_url TEXT NOT NULL DEFAULT ''`)
		return err
	}
	return nil
}

// SavedCatalog returns native saved memberships and the time of a successful check.
// A zero check means unknown, not an empty collection.
func (s *Store) SavedCatalog(ctx context.Context, account, kind string) ([]music.SavedItem, time.Time, error) {
	if err := savedKind(kind); err != nil {
		return nil, time.Time{}, err
	}
	if err := s.ensureSaved(ctx); err != nil {
		return nil, time.Time{}, err
	}
	result, err := withTransactionValue(ctx, s.db, &sql.TxOptions{ReadOnly: true}, func(tx *sql.Tx) (struct {
		items   []music.SavedItem
		checked time.Time
	}, error) {
		var empty struct {
			items   []music.SavedItem
			checked time.Time
		}
		var checked int64
		var err error
		err = tx.QueryRowContext(ctx, `SELECT checked_at FROM saved_state WHERE account=? AND kind=?`, account, kind).Scan(&checked)
		if errors.Is(err, sql.ErrNoRows) {
			return empty, errRollbackOnly
		}
		if err != nil {
			return empty, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,name,artist,artist_ids,added_at,image_url FROM saved_items WHERE account=? AND kind=? ORDER BY position`, account, kind)
		if err != nil {
			return empty, err
		}
		var out []music.SavedItem
		err = readRows(rows, func(rows *sql.Rows) error {
			for rows.Next() {
				var item music.SavedItem
				var ids string
				var added int64
				if err := rows.Scan(&item.ID, &item.Name, &item.Artist, &ids, &added, &item.ImageURL); err != nil {
					return err
				}
				if err := json.Unmarshal([]byte(ids), &item.ArtistIDs); err != nil {
					return err
				}
				if added != 0 {
					item.AddedAt = time.Unix(0, added).UTC()
				}
				out = append(out, item)
			}
			return rows.Err()
		})
		if err != nil {
			return empty, err
		}
		return struct {
			items   []music.SavedItem
			checked time.Time
		}{out, time.Unix(0, checked).UTC()}, nil
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	return result.items, result.checked, nil
}

// PutSavedCatalog atomically replaces one account's one kind, including an empty result.
func (s *Store) PutSavedCatalog(ctx context.Context, account, kind string, items []music.SavedItem, checked time.Time) error {
	if err := savedKind(kind); err != nil {
		return err
	}
	if checked.IsZero() {
		return errors.New("saved collection requires checked time")
	}
	if err := s.ensureSaved(ctx); err != nil {
		return err
	}
	return s.withTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		if _, err = tx.ExecContext(ctx, `DELETE FROM saved_items WHERE account=? AND kind=?`, account, kind); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO saved_items(account,kind,id,name,artist,artist_ids,added_at,position,image_url) VALUES(?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		err = func() (err error) {
			defer func() { err = errors.Join(err, stmt.Close()) }()
			for i, item := range items {
				if item.ID == "" {
					return errors.New("empty saved item ID")
				}
				ids, err := json.Marshal(item.ArtistIDs)
				if err != nil {
					return err
				}
				var added int64
				if !item.AddedAt.IsZero() {
					added = item.AddedAt.UnixNano()
				}
				if _, err := stmt.ExecContext(ctx, account, kind, item.ID, item.Name, item.Artist, string(ids), added, i, item.ImageURL); err != nil {
					return err
				}
			}
			return nil
		}()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO saved_state(account,kind,checked_at) VALUES(?,?,?) ON CONFLICT(account,kind) DO UPDATE SET checked_at=excluded.checked_at`, account, kind, checked.UnixNano()); err != nil {
			return err
		}
		return nil
	})
}
