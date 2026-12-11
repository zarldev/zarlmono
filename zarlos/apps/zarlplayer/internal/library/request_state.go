package library

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) ensureRequestState(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS request_state (account TEXT NOT NULL, service TEXT NOT NULL, item TEXT NOT NULL, status INTEGER NOT NULL, retry_at INTEGER NOT NULL, PRIMARY KEY(account,service,item))`)
	return err
}

// RequestState returns only a status and deadline, never response content.
func (s *Store) RequestState(ctx context.Context, account, service, item string) (int, time.Time, bool, error) {
	if err := s.ensureRequestState(ctx); err != nil {
		return 0, time.Time{}, false, err
	}
	var status int
	var stamp int64
	err := s.db.QueryRowContext(ctx, `SELECT status,retry_at FROM request_state WHERE account=? AND service=? AND item=?`, account, service, item).Scan(&status, &stamp)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, false, nil
	}
	if err != nil {
		return 0, time.Time{}, false, err
	}
	return status, time.Unix(0, stamp).UTC(), true, nil
}

// PutRequestState preserves an outstanding 429 and the latest deadline atomically.
func (s *Store) PutRequestState(ctx context.Context, account, service, item string, status int, retryAt time.Time) error {
	if account == "" || service == "" || item == "" || status < 100 || status > 599 || retryAt.IsZero() {
		return errors.New("library: invalid request state")
	}
	if err := s.ensureRequestState(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO request_state(account,service,item,status,retry_at) VALUES(?,?,?,?,?) ON CONFLICT(account,service,item) DO UPDATE SET status=CASE WHEN request_state.status=429 AND request_state.retry_at>? THEN 429 ELSE excluded.status END, retry_at=MAX(request_state.retry_at,excluded.retry_at)`, account, service, item, status, retryAt.UnixNano(), time.Now().UnixNano())
	return err
}

func (s *Store) ClearRequestState(ctx context.Context, account, service, item string) error {
	if err := s.ensureRequestState(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM request_state WHERE account=? AND service=? AND item=?`, account, service, item)
	return err
}
