package library

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// OperationFailure stores only a local operation's eligibility deadline, never a provider response.
func (s *Store) OperationFailure(ctx context.Context, key string) (time.Time, bool, error) {
	if err := s.ensureOperationFailures(ctx); err != nil {
		return time.Time{}, false, err
	}
	var stamp int64
	err := s.db.QueryRowContext(ctx, `SELECT retry_at FROM operation_backoff WHERE key=?`, key).Scan(&stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return time.Unix(0, stamp).UTC(), true, nil
}

func (s *Store) ensureOperationFailures(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS operation_backoff (key TEXT PRIMARY KEY, retry_at INTEGER NOT NULL)`)
	return err
}

func (s *Store) PutOperationFailure(ctx context.Context, key string, retryAt time.Time) error {
	if key == "" || retryAt.IsZero() {
		return errors.New("library: invalid operation failure")
	}
	if err := s.ensureOperationFailures(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO operation_backoff(key,retry_at) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET retry_at=MAX(retry_at,excluded.retry_at)`, key, retryAt.UnixNano())
	return err
}

func (s *Store) ClearOperationFailure(ctx context.Context, key string) error {
	if err := s.ensureOperationFailures(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM operation_backoff WHERE key=?`, key)
	return err
}
