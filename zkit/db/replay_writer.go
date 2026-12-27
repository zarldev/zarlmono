package db

import (
	"context"
	"database/sql/driver"
	"fmt"
	"sync/atomic"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// replayWriter retains one immutable, committed replay prefix, never payloads.
// SQLite data_version detects commits from other connections, but only when
// compared on the same physical connection. The epoch covers replacement and
// destructive writes on our own connection, including GC and REPLACE deletes.
type replayWriter struct {
	driver.Connector
	epoch atomic.Uint64
	raw   atomic.Bool
	last  atomic.Pointer[verifiedReplay]
}

type verifiedReplay struct {
	epoch   uint64
	version int64
	head    string
}

// Keep the SQLite driver's optional database/sql fast paths and cancellation
// interfaces. The driver keeps pre-update callbacks in a global registry; remove
// ours on physical close, including discarded and replaced connections.
type hookedWriter interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
	sqlite.HookRegisterer
	sqlite.FileControl
	sqlite.DBStatus
}

type replayConn struct{ hookedWriter }

func (c replayConn) Close() error {
	c.RegisterPreUpdateHook(nil)
	return c.hookedWriter.Close()
}

func (w *replayWriter) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := w.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	w.epoch.Add(1)
	hooks, ok := conn.(hookedWriter)
	if !ok {
		w.raw.Store(true) // No reliable local invalidation: always walk the chain.
		return conn, nil
	}
	hooks.RegisterPreUpdateHook(func(change sqlite.SQLitePreUpdateData) {
		if change.Op != sqlite3.SQLITE_INSERT && (change.TableName == "session_history_nodes" || change.TableName == "session_history_values") {
			w.epoch.Add(1)
		}
	})
	return replayConn{hooks}, nil
}

// replayBoundary runs only after the session CAS has taken the SQLite writer
// lock. The only reusable proof is one that survived every invalidation since
// commit. Neither the checkpoint header nor an unchanged session row suffices.
func (tx *Store) replayBoundary(ctx context.Context, head string) (*verifiedReplay, error) {
	if head == "" || tx.writer.raw.Load() {
		return nil, nil //nolint:nilnil // No reusable boundary; perform full verification.
	}
	proof := &verifiedReplay{head: head, epoch: tx.writer.epoch.Load()}
	if err := tx.transaction.QueryRowContext(ctx, "PRAGMA main.data_version").Scan(&proof.version); err != nil {
		return nil, fmt.Errorf("read replay data version: %w", err)
	}
	if last := tx.writer.last.Load(); last != nil && last.epoch == proof.epoch && last.version == proof.version {
		tx.verifiedPrefix = last.head
		tx.prefixEpoch = last.epoch
	}
	return proof, nil
}
