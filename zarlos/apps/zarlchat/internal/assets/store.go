package assets

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

// withTransaction owns commit and rollback, retaining both the operation error
// and an unexpected rollback failure.
func withTransaction(ctx context.Context, db *sql.DB, apply func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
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

// Fetcher is the provider port. The UI never sees this transport boundary.
type Fetcher interface {
	Fetch(context.Context, chat.MediaRef) (chat.RawMedia, error)
}
type record struct {
	result  chat.MediaResult
	small   string
	weight  int
	touched uint64
}
type flight struct {
	cancel   context.CancelFunc
	waiters  int
	complete bool
	result   chat.MediaResult
	err      error
}

// Store owns one account-scoped memory/durable media path and bounded shared
// flights. The caller owns the borrowed database and closes it after Store.Close.
type Store struct {
	ctx     context.Context
	cancel  context.CancelFunc
	db      *sql.DB
	fetcher Fetcher
	mu      sync.Mutex
	closed  bool
	wg      sync.WaitGroup
	running int
	clock   uint64
	bytes   int
	items   map[string]record
	active  map[string]chan struct{}
	flights map[<-chan struct{}]flight
}

// New assembles a media owner without touching disk or starting work.
func New(parent context.Context, db *sql.DB, fetcher Fetcher) *Store {
	ctx, cancel := context.WithCancel(parent)
	return &Store{ctx: ctx, cancel: cancel, db: db, fetcher: fetcher, items: make(map[string]record), active: make(map[string]chan struct{}), flights: make(map[<-chan struct{}]flight)}
}

// Prepare creates only app-owned cache tables. Bytes and metadata commit together.
func (s *Store) Prepare(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS zarlchat_assets(account TEXT NOT NULL,key TEXT NOT NULL,kind TEXT NOT NULL,version INTEGER NOT NULL,data BLOB,fallback BLOB,sha BLOB,width INTEGER NOT NULL,height INTEGER NOT NULL,checked INTEGER NOT NULL,next_check INTEGER NOT NULL,code TEXT NOT NULL,message TEXT NOT NULL,http_status INTEGER NOT NULL,retry_at INTEGER NOT NULL,size INTEGER NOT NULL,accessed INTEGER NOT NULL,PRIMARY KEY(account,key))`)
	return err
}
func stamp(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}
func instant(t int64) time.Time {
	if t == 0 {
		return time.Time{}
	}
	return time.UnixMilli(t)
}

const (
	statusStale       = "stale"
	statusUnavailable = "unavailable"
	layerProvider     = "provider"
)

func key(account string, ref chat.MediaRef) string { return account + "\x00" + ref.Key() }
func reusable(r chat.MediaResult, q chat.MediaQuery) bool {
	if q.Policy == chat.LocalOnly {
		return true
	}
	if !r.State.Problem.RetryAt.IsZero() && time.Now().Before(r.State.Problem.RetryAt) {
		return true
	}
	return q.Policy == chat.PreferLocal && r.HasAsset() && (r.State.NextCheck.IsZero() || time.Now().Before(r.State.NextCheck))
}
func (s *Store) memory(k string) (chat.MediaResult, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[k]
	if !ok {
		return chat.MediaResult{}, "", false
	}
	s.clock++
	item.touched = s.clock
	s.items[k] = item
	result := item.result
	result.State.Layer = "memory"
	if result.HasAsset() && !result.State.NextCheck.IsZero() && time.Now().After(result.State.NextCheck) {
		result.State.Status = statusStale
	}
	return result, item.small, true
}
func (s *Store) remember(ctx context.Context, k string, r chat.MediaResult, small string) {
	weight := len(r.Asset.Data) + len(small)
	if r.Asset.Fallback != nil {
		b := r.Asset.Fallback.Bounds()
		weight += b.Dx() * b.Dy() * 4
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || ctx.Err() != nil {
		return
	}
	if old, ok := s.items[k]; ok {
		s.bytes -= old.weight
		delete(s.items, k)
	}
	if weight > 96<<20 {
		return
	}
	s.clock++
	s.items[k] = record{r, small, weight, s.clock}
	s.bytes += weight
	for len(s.items) > 96 || s.bytes > 96<<20 {
		oldest := ""
		var tick uint64
		for id, item := range s.items {
			if oldest == "" || item.touched < tick {
				oldest, tick = id, item.touched
			}
		}
		s.bytes -= s.items[oldest].weight
		delete(s.items, oldest)
	}
}
func (s *Store) local(ctx context.Context, account string, ref chat.MediaRef) (chat.MediaResult, string, bool) {
	if r, small, ok := s.memory(key(account, ref)); ok {
		return r, small, true
	}
	var kind string
	var version, width, height int
	var data, small, hash []byte
	var checked, next, retry int64
	var p chat.MediaError
	err := s.db.QueryRowContext(ctx, `SELECT kind,version,data,fallback,sha,width,height,checked,next_check,code,message,http_status,retry_at FROM zarlchat_assets WHERE account=? AND key=? AND size>=0 AND size<=68157440 AND (data IS NULL OR (kind='video' AND length(data)<=67108864) OR (kind<>'video' AND length(data)<=4194304)) AND (fallback IS NULL OR length(fallback)<=307200) AND length(code)<=64 AND length(message)<=512`, account, ref.Key()).Scan(&kind, &version, &data, &small, &hash, &width, &height, &checked, &next, &p.Code, &p.Message, &p.HTTPStatus, &retry)
	if err != nil || version != 1 || kind != string(ref.Kind) {
		return chat.MediaResult{}, "", false
	}
	p.RetryAt = instant(retry)
	result := chat.MediaResult{State: chat.MediaState{Layer: "local", Status: statusUnavailable, CheckedAt: instant(checked), NextCheck: instant(next), Problem: p}}
	if len(data) > 0 {
		digest := sha256.Sum256(data)
		if len(hash) != len(digest) || string(hash) != string(digest[:]) {
			return chat.MediaResult{}, "", false
		}
		asset, err := prepared(ref.Kind, string(data), string(small), width, height)
		if err != nil {
			return chat.MediaResult{}, "", false
		}
		result.Asset = asset
		result.State.Status = "ready"
		if (!result.State.NextCheck.IsZero() && time.Now().After(result.State.NextCheck)) || (p.Code != "" && p.Code != "storage") {
			result.State.Status = statusStale
		}
	}
	s.remember(ctx, key(account, ref), result, string(small))
	return result, string(small), true
}
func (s *Store) persist(ctx context.Context, account string, ref chat.MediaRef, r chat.MediaResult, small string) error {
	digest := sha256.Sum256([]byte(r.Asset.Data))
	p := r.State.Problem
	return withTransaction(ctx, s.db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO zarlchat_assets(account,key,kind,version,data,fallback,sha,width,height,checked,next_check,code,message,http_status,retry_at,size,accessed) VALUES(?,?,?,1,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(account,key) DO UPDATE SET kind=excluded.kind,version=excluded.version,data=excluded.data,fallback=excluded.fallback,sha=excluded.sha,width=excluded.width,height=excluded.height,checked=excluded.checked,next_check=excluded.next_check,code=excluded.code,message=excluded.message,http_status=excluded.http_status,retry_at=excluded.retry_at,size=excluded.size,accessed=excluded.accessed`, account, ref.Key(), string(ref.Kind), []byte(r.Asset.Data), []byte(small), digest[:], r.Asset.Width, r.Asset.Height, stamp(r.State.CheckedAt), stamp(r.State.NextCheck), p.Code, p.Message, p.HTTPStatus, stamp(p.RetryAt), len(r.Asset.Data)+len(small), time.Now().UnixMilli())
		if err != nil {
			return err
		}
		// Bound both bytes and count; never turn a failed replacement into a cache wipe.
		rows, err := tx.QueryContext(ctx, `SELECT account,key,size FROM zarlchat_assets ORDER BY accessed DESC`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		type victim struct{ account, key string }
		var remove []victim
		var total int64
		count := 0
		for rows.Next() {
			var a, k string
			var size int64
			if err := rows.Scan(&a, &k, &size); err != nil {
				return errors.Join(err, rows.Close())
			}
			count++
			total += size
			if count > 512 || total > 256<<20 {
				remove = append(remove, victim{a, k})
			}
		}
		if err := rows.Err(); err != nil {
			return errors.Join(err, rows.Close())
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, v := range remove {
			if _, err := tx.ExecContext(ctx, `DELETE FROM zarlchat_assets WHERE account=? AND key=?`, v.account, v.key); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *Store) load(ctx, finishParent context.Context, account string, ref chat.MediaRef, q chat.MediaQuery) (chat.MediaResult, error) {
	old, small, found := s.local(ctx, account, ref)
	if found && reusable(old, q) {
		return old, nil
	}
	if q.Policy == chat.LocalOnly {
		return chat.MediaResult{State: chat.MediaState{Status: statusUnavailable, Layer: "local", Problem: chat.MediaError{Code: "local-miss"}}}, nil
	}
	select {
	case <-ctx.Done():
		return chat.MediaResult{}, ctx.Err()
	case <-time.After(100 * time.Millisecond):
	}
	raw, err := s.fetcher.Fetch(ctx, ref)
	var result chat.MediaResult
	if err == nil {
		var asset chat.Asset
		asset, small, err = Prepare(raw)
		if err == nil {
			result = chat.MediaResult{Asset: asset, State: chat.MediaState{Layer: layerProvider, Status: "ready", CheckedAt: time.Now()}}
			if ref.Kind == chat.Avatar {
				result.State.NextCheck = time.Now().Add(30 * time.Minute)
			}
		}
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return chat.MediaResult{}, ctx.Err()
		}
		p := chat.MediaError{Code: "provider", Message: "Media request failed"}
		var typed chat.MediaError
		if errors.As(err, &typed) {
			p = typed
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			p = chat.MediaError{Code: "timeout", Message: "Media request timed out"}
		}
		if p.RetryAt.IsZero() {
			p.RetryAt = time.Now().Add(time.Minute)
		}
		result = old
		result.State.Layer = layerProvider
		result.State.Problem = p
		result.State.Status = statusUnavailable
		if result.HasAsset() {
			result.State.Status = statusStale
		}
		if ref.Kind == chat.Avatar && (p.Code == "denied" || p.Code == "not-found") {
			result.Asset = chat.Asset{}
			small = ""
			result.State.Status = statusUnavailable
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return chat.MediaResult{}, ctx.Err()
	}
	cacheCtx := ctx
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		var cancel context.CancelFunc
		cacheCtx, cancel = context.WithTimeout(finishParent, 2*time.Second)
		defer cancel()
	}
	if err := s.persist(cacheCtx, account, ref, result, small); err != nil && result.HasAsset() {
		result.State.Problem = chat.MediaError{Code: "storage", Message: "Media available; local cache write failed"}
	}
	s.remember(cacheCtx, key(account, ref), result, small)
	return result, nil
}

// Get is local-first and shares one owned job per account/ref. Last foreground
// release cancels work; all worker goroutines are joined by Close.
func (s *Store) Get(ctx context.Context, account string, ref chat.MediaRef, q chat.MediaQuery) (chat.MediaResult, error) {
	if err := ctx.Err(); err != nil {
		return chat.MediaResult{}, err
	}
	k := key(account, ref)
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return chat.MediaResult{}, context.Canceled
	}
	if r, _, ok := s.memory(k); ok && reusable(r, q) {
		return r, nil
	}
	jobKey := k
	if q.Policy == chat.LocalOnly {
		jobKey += "\x00local"
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return chat.MediaResult{}, context.Canceled
	}
	done, ok := s.active[jobKey]
	if !ok {
		if s.running >= 4 {
			s.mu.Unlock()
			return chat.MediaResult{State: chat.MediaState{Status: statusUnavailable, Problem: chat.MediaError{Code: "capacity", Message: "Media requests are busy", RetryAt: time.Now().Add(time.Second)}}}, nil
		}
		budget := 30 * time.Second
		if ref.Kind == chat.Video {
			budget = 90 * time.Second
		}
		if ref.Kind == chat.Avatar {
			budget = 10 * time.Second
		}
		base, cancel := context.WithCancel(s.ctx)
		work, stopBudget := context.WithTimeout(base, budget)
		done = make(chan struct{})
		s.active[jobKey] = done
		s.flights[done] = flight{cancel: cancel}
		s.running++
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer stopBudget()
			result, err := s.load(work, base, account, ref, q)
			cancel()
			s.mu.Lock()
			f := s.flights[done]
			f.result, f.err, f.complete = result, err, true
			s.running--
			if s.active[jobKey] == done {
				delete(s.active, jobKey)
			}
			if f.waiters == 0 {
				delete(s.flights, done)
			} else {
				s.flights[done] = f
			}
			close(done)
			s.mu.Unlock()
		}()
	}
	f := s.flights[done]
	f.waiters++
	s.flights[done] = f
	s.mu.Unlock()
	defer s.release(jobKey, done)
	select {
	case <-ctx.Done():
		return chat.MediaResult{}, ctx.Err()
	case <-s.ctx.Done():
		return chat.MediaResult{}, context.Canceled
	case <-done:
	}
	s.mu.Lock()
	f = s.flights[done]
	s.mu.Unlock()
	return f.result, f.err
}
func (s *Store) release(k string, done <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.flights[done]
	if !ok {
		return
	}
	f.waiters--
	if f.waiters == 0 {
		if !f.complete {
			f.cancel()
			if s.active[k] == done {
				delete(s.active, k)
			}
		} else {
			delete(s.flights, done)
			return
		}
	}
	s.flights[done] = f
}

// Invalidate removes one resource after a revocation or profile-picture change.
func (s *Store) Invalidate(ctx context.Context, account string, ref chat.MediaRef) error {
	k := key(account, ref)
	s.mu.Lock()
	if item, ok := s.items[k]; ok {
		s.bytes -= item.weight
		delete(s.items, k)
	}
	for _, jobKey := range []string{k, k + "\x00local"} {
		if done, ok := s.active[jobKey]; ok {
			f := s.flights[done]
			f.cancel()
			delete(s.active, jobKey)
		}
	}
	s.mu.Unlock()
	_, err := s.db.ExecContext(ctx, `DELETE FROM zarlchat_assets WHERE account=? AND key=?`, account, ref.Key())
	return err
}

// Close cancels every owned flight and joins it before the database owner exits.
func (s *Store) Close() error {
	s.mu.Lock()
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
	return nil
}
