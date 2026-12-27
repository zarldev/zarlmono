package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/zarldev/zarlmono/zkit/db/gen"
)

// ErrSessionWriterWait marks cancellation or timeout before a session write
// could acquire its writer. It never identifies a failed transaction body.
var ErrSessionWriterWait = errors.New("waiting for session writer")

// ErrSessionStorageUnavailable marks a session store that cannot accept a
// persistence operation at all (for example, because its database is closed).
// Callers can classify this with errors.Is without inspecting driver text.
var ErrSessionStorageUnavailable = errors.New("session storage unavailable")

// withSettlementWriter owns the existing writer connection until the original
// busy policy has been restored or the connection has been discarded. The
// database/sql pool remains the sole in-process writer queue for this Store.
func (s *Store) withSettlementWriter(ctx, waitCtx context.Context, fn func(*Store) error) error {
	if _, ok := waitCtx.Deadline(); !ok {
		return s.WithTx(ctx, func(tx *Store) error {
			if err := tx.q.AcquireCheckpointWrite(ctx); err != nil {
				return fmt.Errorf("acquire checkpoint write: %w", err)
			}
			return fn(tx)
		})
	}
	conn, err := s.db.Conn(waitCtx)
	if err != nil {
		if waitCtx.Err() != nil && errors.Is(err, waitCtx.Err()) {
			return fmt.Errorf("%w: %w", ErrSessionWriterWait, err)
		}
		return fmt.Errorf("%w: reserve settlement writer: %w", ErrSessionStorageUnavailable, err)
	}
	defer func() { _ = conn.Close() }()
	var previous int
	if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&previous); err != nil {
		return fmt.Errorf("read writer busy timeout: %w", err)
	}
	defer restoreSettlementBusyTimeout(ctx, conn, previous)
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout = 0"); err != nil {
		return fmt.Errorf("set settlement busy timeout: %w", err)
	}

	const busyRetryInterval = 10 * time.Millisecond
	for {
		if err := waitCtx.Err(); err != nil {
			return fmt.Errorf("%w: %w", ErrSessionWriterWait, err)
		}
		retry, err := s.trySettlementWriter(ctx, waitCtx, conn, fn)
		if !retry {
			return err
		}
		timer := time.NewTimer(busyRetryInterval)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return fmt.Errorf("%w: %w", ErrSessionWriterWait, waitCtx.Err())
		case <-timer.C:
		}
	}
}

//nolint:nonamedreturns // Deferred rollback must be able to suppress retry without masking the operation error.
func (s *Store) trySettlementWriter(ctx, waitCtx context.Context, conn *sql.Conn, fn func(*Store) error) (retry bool, err error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		// Beginning a transaction failed without a handle to clean it up.
		discardSettlementWriter(conn)
		return false, fmt.Errorf("%w: begin tx: %w", ErrSessionStorageUnavailable, err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			// ErrTxDone does not prove cleanup: database/sql may be rolling
			// back asynchronously, or a failed Commit may have made the
			// sql.Tx terminal while leaving the SQLite transaction open.
			// Cancellation can win after BUSY or just before an operation
			// sees ErrTxDone. Expose it without hiding the original error.
			if cause := ctx.Err(); cause != nil && errors.Is(rollbackErr, sql.ErrTxDone) && (retry || errors.Is(err, sql.ErrTxDone)) {
				err = fmt.Errorf("%w: %w", err, cause)
			}
			// Keep the original save error and never retry on this connection.
			retry = false
			discardSettlementWriter(conn)
		}
	}()
	queries := gen.New(tx)
	if err := queries.AcquireCheckpointWrite(waitCtx); err != nil {
		if waitCtx.Err() != nil {
			return false, fmt.Errorf("%w: %w", ErrSessionWriterWait, waitCtx.Err())
		}
		var cause *sqlite.Error
		// Only first-statement BUSY is eligible; the deferred rollback
		// must then succeed before this attempt can be retried.
		busy := errors.As(err, &cause) && cause.Code() == sqlite3.SQLITE_BUSY
		return busy, fmt.Errorf("acquire checkpoint write: %w", err)
	}
	if err := fn(&Store{db: s.db, reader: s.reader, q: queries, read: queries, inTx: true, writer: s.writer, transaction: tx}); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit tx: %w", err)
	}
	committed = true
	return false, nil
}

func restoreSettlementBusyTimeout(ctx context.Context, conn *sql.Conn, previous int) {
	const restoreBudget = time.Second
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreBudget)
	defer cancel()
	// SQLite PRAGMA assignment does not accept SQL parameter binding; previous
	// is the integer scanned from this connection before changing its policy.
	if _, err := conn.ExecContext(cleanupCtx, fmt.Sprintf("PRAGMA busy_timeout = %d", previous)); err != nil && !errors.Is(err, sql.ErrConnDone) {
		// Never report a successful commit as failed just because connection
		// cleanup failed. Prevent pooling a connection with unknown policy.
		discardSettlementWriter(conn)
	}
}

func discardSettlementWriter(conn *sql.Conn) {
	// The Conn is still reserved. Raw marks it bad, and database/sql waits
	// for any in-flight Tx cleanup before releasing it as a bad connection.
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}
