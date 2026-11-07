package library

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// ensureCatalogTables runs before a transaction on the store's single connection.
func (s *Store) ensureCatalogTables(ctx context.Context) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS catalog_items (account TEXT NOT NULL, id TEXT NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL, version TEXT NOT NULL, folder TEXT NOT NULL, image_url TEXT NOT NULL DEFAULT '', position INTEGER NOT NULL, PRIMARY KEY(account,id))`,
		`CREATE TABLE IF NOT EXISTS catalog_state (account TEXT PRIMARY KEY, checked_at INTEGER NOT NULL)`,
	} {
		if _, err := s.db.ExecContext(ctx, ddl); err != nil {
			return err
		}
	}
	return nil
}

// migrateCatalogImage runs at Open, before catalog readers can use this store.
func (s *Store) migrateCatalogImage(ctx context.Context) error {
	if err := s.ensureCatalogTables(ctx); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(catalog_items)`)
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
	if err != nil || found {
		return err
	}
	_, err = s.db.ExecContext(ctx, `ALTER TABLE catalog_items ADD COLUMN image_url TEXT NOT NULL DEFAULT ''`)
	return err
}

// Catalog returns only saved-playlist metadata, never a complete track snapshot.
func (s *Store) Catalog(ctx context.Context, account string) ([]music.Playlist, time.Time, error) {
	if err := s.ensureCatalogTables(ctx); err != nil {
		return nil, time.Time{}, err
	}
	result, err := withTransactionValue(ctx, s.db, &sql.TxOptions{ReadOnly: true}, func(tx *sql.Tx) (struct {
		items   []music.Playlist
		checked time.Time
	}, error) {
		var empty struct {
			items   []music.Playlist
			checked time.Time
		}
		var checked int64
		var err error
		err = tx.QueryRowContext(ctx, `SELECT checked_at FROM catalog_state WHERE account=?`, account).Scan(&checked)
		if errors.Is(err, sql.ErrNoRows) {
			return empty, errRollbackOnly
		}
		if err != nil {
			return empty, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,name,description,version,folder,image_url FROM catalog_items WHERE account=? ORDER BY position`, account)
		if err != nil {
			return empty, err
		}
		var out []music.Playlist
		err = readRows(rows, func(rows *sql.Rows) error {
			for rows.Next() {
				var p music.Playlist
				if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.Version, &p.Status, &p.ImageURL); err != nil {
					return err
				}
				out = append(out, p)
			}
			return rows.Err()
		})
		if err != nil {
			return empty, err
		}
		return struct {
			items   []music.Playlist
			checked time.Time
		}{out, time.Unix(0, checked).UTC()}, nil
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	return result.items, result.checked, nil
}

// PutCatalog atomically replaces an account's metadata index without touching snapshots.
func (s *Store) PutCatalog(ctx context.Context, account string, lists []music.Playlist, checkedAt time.Time) error {
	if err := s.ensureCatalogTables(ctx); err != nil {
		return err
	}
	return s.withTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		if _, err = tx.ExecContext(ctx, `DELETE FROM catalog_items WHERE account=?`, account); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO catalog_items(account,id,name,description,version,folder,image_url,position) VALUES(?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		err = func() (err error) {
			defer func() { err = errors.Join(err, stmt.Close()) }()
			for i, p := range lists {
				if p.ID == "" {
					return errors.New("library: empty catalog playlist ID")
				}
				if _, err := stmt.ExecContext(ctx, account, p.ID, p.Name, p.Description, p.Version, p.Status, p.ImageURL, i); err != nil {
					return err
				}
			}
			return nil
		}()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_state(account,checked_at) VALUES(?,?) ON CONFLICT(account) DO UPDATE SET checked_at=excluded.checked_at`, account, checkedAt.UnixNano()); err != nil {
			return err
		}
		return nil
	})
}
