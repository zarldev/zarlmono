package assets

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

const maxImage = 4 << 20

type entry struct {
	art   music.Artwork
	layer music.Layer
	at    time.Time
	err   error
}
type record struct {
	key   string
	value entry
}

// resultSlot retains one operation's entry until its last Get lease is released.
// A slot may be empty when another store admitted the shared operation.
type resultSlot struct {
	value entry
	ready bool
	refs  int
}

type prefetchJob struct {
	ids    []string
	ctx    context.Context
	cancel context.CancelFunc
}

// Store owns decoded assets and durable public CDN bytes; operations.Manager owns flights.
type Store struct {
	mu                 sync.Mutex
	ctx                context.Context
	cancel             context.CancelFunc
	wg                 sync.WaitGroup
	operations         *operations.Manager
	ownOps             bool
	namespace          string
	dir                string
	policy             music.ArtworkPolicy
	failureTTL         time.Duration
	networkQuietPeriod time.Duration
	client             *http.Client
	items              map[string]*list.Element
	order              list.List
	bytes              int
	closed             bool
	diskMu             sync.Mutex
	prefetch           chan prefetchJob
	prefetchKey        string
	jobCancel          context.CancelFunc
	prefetchWG         sync.WaitGroup
	results            map[<-chan struct{}]*resultSlot
	ingest             func([]byte, string) (music.Artwork, error)
}

// Config optionally shares an operation owner and sets artwork timing policies.
// Namespace isolates keys within the shared owner.
type Config struct {
	Operations         *operations.Manager
	OperationNamespace string
	// NetworkQuietPeriod delays an uncached network fetch; zero uses the default.
	NetworkQuietPeriod time.Duration
	// FailureTTL controls negative-cache expiry; zero uses the default.
	FailureTTL time.Duration
}

func New(parent context.Context, dir string, policy music.ArtworkPolicy, transport http.RoundTripper) (*Store, error) {
	return NewWithConfig(parent, dir, policy, transport, Config{})
}

func NewWithConfig(parent context.Context, dir string, policy music.ArtworkPolicy, transport http.RoundTripper, cfg Config) (*Store, error) {
	p, err := music.ValidateArtworkPolicy(policy)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	if transport == nil {
		transport = http.DefaultTransport
	}
	if cfg.OperationNamespace == "" {
		cfg.OperationNamespace = "artwork"
	}
	ownOps := cfg.Operations == nil
	if ownOps {
		cfg.Operations = operations.New(ctx, 64)
	}
	quietPeriod := cfg.NetworkQuietPeriod
	if quietPeriod == 0 {
		quietPeriod = 150 * time.Millisecond
	}
	failureTTL := cfg.FailureTTL
	if failureTTL == 0 {
		failureTTL = time.Minute
	}
	s := &Store{ctx: ctx, cancel: cancel, operations: cfg.Operations, ownOps: ownOps, namespace: cfg.OperationNamespace, dir: dir, policy: p, failureTTL: failureTTL, networkQuietPeriod: quietPeriod, client: &http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || !allowed(req.URL) {
			return errors.New("artwork redirect refused")
		}
		return nil
	}}, items: make(map[string]*list.Element), results: make(map[<-chan struct{}]*resultSlot), prefetch: make(chan prefetchJob, 1)}
	s.ingest = decode
	s.prefetchWG.Add(1)
	go s.prefetchLoop()
	return s, nil
}
func allowed(u *url.URL) bool {
	h := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && u.User == nil && u.Fragment == "" && u.Port() == "" && (h == "i.scdn.co" || h == "mosaic.scdn.co" || h == "spotifycdn.com" || strings.HasSuffix(h, ".spotifycdn.com"))
}
func ValidURL(id string) bool { u, e := url.Parse(id); return e == nil && allowed(u) }
func (s *Store) remove(el *list.Element) {
	r, ok := el.Value.(record)
	if !ok {
		return
	}
	delete(s.items, r.key)
	s.bytes -= len(r.value.art.PNG)
	s.order.Remove(el)
}
func (s *Store) cached(id string) (entry, bool) {
	el := s.items[id]
	if el == nil {
		return entry{}, false
	}
	r, ok := el.Value.(record)
	if !ok {
		return entry{}, false
	}
	v := r.value
	if v.err != nil && len(v.art.PNG) == 0 && time.Since(v.at) >= s.failureTTL {
		s.remove(el)
		return entry{}, false
	}
	s.order.MoveToFront(el)
	v.layer = music.Memory
	return v, true
}
func (s *Store) put(id string, v *entry) {
	if v.err != nil && (errors.Is(v.err, context.Canceled) || errors.Is(v.err, context.DeadlineExceeded) || errors.Is(v.err, os.ErrNotExist)) {
		return
	}
	if len(v.art.PNG) > 32<<20 {
		return
	}
	if el := s.items[id]; el != nil {
		s.remove(el)
	}
	if v.err != nil && len(v.art.PNG) == 0 {
		v.at = time.Now()
	}
	el := s.order.PushFront(record{id, *v})
	s.items[id] = el
	s.bytes += len(v.art.PNG)
	for s.order.Len() > 64 || s.bytes > 32<<20 {
		s.remove(s.order.Back())
	}
}

// Get returns the actual source layer. LocalOnly never opens a network connection.
func (s *Store) Get(ctx context.Context, id string, localOnly bool) (music.Artwork, music.Layer, time.Time, error) {
	if !ValidURL(id) {
		return music.Artwork{}, "", time.Time{}, music.ErrInvalidRef
	}
	if err := ctx.Err(); err != nil {
		return music.Artwork{}, "", time.Time{}, err
	}
	s.mu.Lock()
	if s.closed || s.ctx.Err() != nil {
		s.mu.Unlock()
		return music.Artwork{}, "", time.Time{}, context.Canceled
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()

	s.mu.Lock()
	if s.closed || s.ctx.Err() != nil {
		s.mu.Unlock()
		return music.Artwork{}, "", time.Time{}, context.Canceled
	}
	if v, ok := s.cached(id); ok && (v.err == nil || !localOnly) {
		s.mu.Unlock()
		return v.art.Clone(), v.layer, v.at, v.err
	}
	s.mu.Unlock()

	key := s.namespace + "\x00" + id
	if localOnly {
		key += "\x00local"
	}
	// Serialize admission and registration so a joiner always finds its leader's
	// slot, even if the callback completes immediately after Acquire.
	s.mu.Lock()
	slot := &resultSlot{}
	lease, err := s.operations.Acquire(ctx, key, operations.Policy{Budget: 10 * time.Second}, false, func(jobCtx context.Context) error {
		s.mu.Lock()
		if s.closed || s.ctx.Err() != nil {
			s.mu.Unlock()
			return context.Canceled
		}
		s.wg.Add(1)
		// Admission raced another completed Get after its cache lookup.
		if v, ok := s.cached(id); ok && (v.err == nil || !localOnly) {
			slot.value, slot.ready = v, true
			s.mu.Unlock()
			s.wg.Done()
			return v.err
		}
		s.mu.Unlock()
		defer s.wg.Done()
		loadCtx, cancel := context.WithCancel(jobCtx)
		stop := context.AfterFunc(s.ctx, cancel)
		defer func() { stop(); cancel() }()
		v := s.load(loadCtx, id, localOnly)
		if cause := context.Cause(jobCtx); cause != nil {
			v = entry{err: cause}
		} else if err := loadCtx.Err(); err != nil {
			v = entry{err: err}
		}
		s.mu.Lock()
		if !s.closed && s.ctx.Err() == nil && (v.err == nil || !localOnly) && (ctx.Err() == nil || v.err == nil || len(v.art.PNG) != 0) {
			s.put(id, &v)
		}
		slot.value, slot.ready = v, true
		s.mu.Unlock()
		return v.err
	})
	if err != nil {
		s.mu.Unlock()
		return music.Artwork{}, "", time.Time{}, err
	}
	done := lease.Done()
	if existing := s.results[done]; existing != nil {
		slot = existing
	} else {
		s.results[done] = slot
	}
	slot.refs++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		lease.Release()
		slot.refs--
		if slot.refs == 0 {
			delete(s.results, done)
		}
		s.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return music.Artwork{}, "", time.Time{}, ctx.Err()
	case <-s.ctx.Done():
		return music.Artwork{}, "", time.Time{}, context.Canceled
	case <-lease.Done():
	}
	if err := ctx.Err(); err != nil {
		return music.Artwork{}, "", time.Time{}, err
	}
	if s.ctx.Err() != nil {
		return music.Artwork{}, "", time.Time{}, context.Canceled
	}
	// The callback publishes its entry before the manager closes Done. Keep it
	// available for every lease, independently of LRU eviction or disk writes.
	s.mu.Lock()
	v, ok := slot.value, slot.ready
	s.mu.Unlock()
	if ok {
		return v.art.Clone(), v.layer, v.at, lease.Err()
	}
	// An external owner may share a key with a different store/cache. Its disk
	// result is still usable here without starting a second network request.
	if err := lease.Err(); err != nil {
		return music.Artwork{}, "", time.Time{}, err
	}
	v = s.load(ctx, id, true)
	return v.art.Clone(), v.layer, v.at, v.err
}
func (s *Store) path(id string) string {
	return filepath.Join(s.dir, "artwork", fmt.Sprintf("%x.img", sha256.Sum256([]byte(id))))
}
func decode(data []byte, id string) (music.Artwork, error) {
	if len(data) == 0 || len(data) > maxImage {
		return music.Artwork{}, errors.New("invalid artwork size")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 2048 || cfg.Height > 2048 || int64(cfg.Width)*int64(cfg.Height) > 4_000_000 {
		return music.Artwork{}, errors.New("invalid artwork dimensions or format")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return music.Artwork{}, err
	}
	art := music.Artwork{ID: id, PNG: data, Width: cfg.Width, Height: cfg.Height, FallbackRows: prepareRows(img), PreparedVersion: preparedVersion}
	if format == "png" {
		return art, nil
	}
	var out bytes.Buffer
	if err = png.Encode(&out, img); err != nil {
		return music.Artwork{}, err
	}
	if out.Len() > maxImage {
		return music.Artwork{}, errors.New("artwork exceeds limit")
	}
	art.PNG = out.Bytes()
	return art, nil
}
func (s *Store) load(ctx context.Context, id string, localOnly bool) entry {
	path := s.path(id)
	if v, ok := s.readLocal(path, id); ok {
		return v
	}
	if localOnly {
		return entry{err: os.ErrNotExist}
	}
	// Let transient cursor selections cancel before any HTTP. Local assets
	// above bypass this period entirely; the TUI never delays the Get itself.
	if s.networkQuietPeriod > 0 {
		timer := time.NewTimer(s.networkQuietPeriod)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return entry{err: ctx.Err()}
		}
	}
	// A prefetch or another process may have populated the file while waiting.
	if v, ok := s.readLocal(path, id); ok {
		return v
	}
	requestCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, id, nil)
	if err != nil {
		return entry{err: errors.New("invalid artwork request")}
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return entry{err: ctx.Err()}
		}
		return entry{err: errors.New("artwork download unavailable")}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return entry{err: fmt.Errorf("artwork HTTP %d", resp.StatusCode)}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImage+1))
	if err != nil {
		return entry{err: errors.New("artwork download incomplete")}
	}
	art, err := s.ingest(data, id)
	if err != nil {
		return entry{err: errors.New("invalid artwork image")}
	}
	at := time.Now()
	if s.dir != "" {
		if err := s.write(path, art); err != nil {
			return entry{art: art, layer: music.Provider, at: at, err: ErrPersist}
		}
	}
	return entry{art: art, layer: music.Provider, at: at}
}

// readLocal upgrades legacy or damaged metadata using local PNG bytes only.
func (s *Store) readLocal(path, id string) (entry, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxImage {
		return entry{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil || int64(len(data)) != info.Size() {
		return entry{}, false
	}
	if art, ok := readPrepared(path, id, data); ok {
		// Limit LRU timestamp writes to at most once per hour per asset.
		if time.Since(info.ModTime()) >= time.Hour {
			now := time.Now()
			_ = os.Chtimes(path, now, now)
			_ = os.Chtimes(metadataPath(path), now, now)
		}
		return entry{art: art, layer: music.Local, at: info.ModTime()}, true
	}
	art, err := s.ingest(data, id)
	if err != nil {
		return entry{}, false
	}
	result := entry{art: art, layer: music.Local, at: info.ModTime()}
	if s.dir != "" {
		if err := s.write(path, art); err != nil {
			result.err = ErrPersist
		}
	}
	return result, true
}

var ErrPersist = errors.New("artwork could not be cached")

func (s *Store) write(path string, art music.Artwork) error {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	folder := filepath.Dir(path)
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	meta, err := json.Marshal(metadataFor(art))
	if err != nil || len(meta) > maxMetadata {
		return ErrPersist
	}
	if err := writeAtomic(path, art.PNG); err != nil {
		return err
	}
	// Metadata is the last commit marker; a crash between renames is repaired locally.
	if err := writeAtomic(metadataPath(path), meta); err != nil {
		return err
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	type item struct {
		path string
		size int64
		at   time.Time
	}
	var files []item
	var total int64
	seen := make(map[string]bool)
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".img" {
			continue
		}
		i, err := e.Info()
		if err != nil || !i.Mode().IsRegular() {
			continue
		}
		p := filepath.Join(folder, e.Name())
		size := i.Size()
		if mi, err := os.Lstat(metadataPath(p)); err == nil && mi.Mode().IsRegular() {
			size += mi.Size()
		}
		files = append(files, item{p, size, i.ModTime()})
		total += size
		seen[metadataPath(p)] = true
	}
	// Clean orphaned metadata left by older evictions or interrupted writers.
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".meta.json") {
			p := filepath.Join(folder, e.Name())
			if !seen[p] {
				_ = os.Remove(p)
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].at.Before(files[j].at) })
	for len(files) > s.policy.MaxEntries || total > s.policy.MaxBytes {
		old := files[0]
		files = files[1:]
		if os.Remove(old.path) == nil {
			total -= old.size
			_ = os.Remove(metadataPath(old.path))
		}
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".art-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		return errors.Join(err, f.Close())
	}
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *Store) Close() {
	s.mu.Lock()
	s.closed = true
	if s.jobCancel != nil {
		s.jobCancel()
	}
	s.cancel()
	s.mu.Unlock()
	s.prefetchWG.Wait()
	s.wg.Wait()
	if s.ownOps {
		s.operations.Close()
	}
}
