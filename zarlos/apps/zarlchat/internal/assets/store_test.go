package assets_test

import (
	"bytes"
	"context"
	"database/sql"
	"image"
	"image/png"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/assets"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

type source struct {
	mu               sync.Mutex
	calls            int
	data             []byte
	err              error
	started, release chan struct{}
}

func (f *source) Fetch(ctx context.Context, ref chat.MediaRef) (chat.RawMedia, error) {
	f.mu.Lock()
	f.calls++
	data, err := append([]byte(nil), f.data...), f.err
	started, release := f.started, f.release
	f.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return chat.RawMedia{}, ctx.Err()
		}
	}
	return chat.RawMedia{Kind: ref.Kind, Data: data}, err
}
func fixture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 640, 400))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func database(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}
func store(t *testing.T, db *sql.DB, f *source) *assets.Store {
	t.Helper()
	s := assets.New(t.Context(), db, f)
	if err := s.Prepare(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}
func TestLocalFirstNativeQualityAndRestart(t *testing.T) {
	db := database(t)
	f := &source{data: fixture(t)}
	s := store(t, db, f)
	ctx := t.Context()
	ref := chat.MediaRef{Kind: chat.Photo, ChatID: "chat", MessageID: "1"}
	r, err := s.Get(ctx, "account-a", ref, chat.MediaQuery{Policy: chat.LocalOnly})
	if err != nil || r.HasAsset() || f.calls != 0 {
		t.Fatal("local read admitted provider", err)
	}
	r, err = s.Get(ctx, "account-a", ref, chat.MediaQuery{})
	if err != nil || !r.HasAsset() || r.Asset.Width != 640 || r.State.Layer != "provider" {
		t.Fatal("native image was degraded", r.State, err)
	}
	r, err = s.Get(ctx, "account-a", ref, chat.MediaQuery{})
	if err != nil || r.State.Layer != "memory" || f.calls != 1 {
		t.Fatal("memory cache missed", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2 := store(t, db, f)
	r, err = s2.Get(ctx, "account-a", ref, chat.MediaQuery{Policy: chat.LocalOnly})
	if err != nil || !r.HasAsset() || r.State.Layer != "local" || f.calls != 1 {
		t.Fatal("restart cache missed", r.State, err)
	}
	r, err = s2.Get(ctx, "account-b", ref, chat.MediaQuery{Policy: chat.LocalOnly})
	if err != nil || r.HasAsset() {
		t.Fatal("account cache crossed", err)
	}
}
func TestRefreshFailureRetainsGoodAssetAndBackoff(t *testing.T) {
	db := database(t)
	f := &source{data: fixture(t)}
	s := store(t, db, f)
	ctx := t.Context()
	ref := chat.MediaRef{Kind: chat.Photo, ChatID: "chat", MessageID: "1"}
	if _, err := s.Get(ctx, "account", ref, chat.MediaQuery{}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.err = chat.MediaError{Code: "network", Message: "network unavailable"}
	f.mu.Unlock()
	r, err := s.Get(ctx, "account", ref, chat.MediaQuery{Policy: chat.Revalidate})
	if err != nil || !r.HasAsset() || r.State.Status != "stale" || r.State.Problem.Code != "network" {
		t.Fatal("cached image erased", r.State, err)
	}
	count := f.calls
	if _, err := s.Get(ctx, "account", ref, chat.MediaQuery{Policy: chat.Revalidate}); err != nil {
		t.Fatal(err)
	}
	if f.calls != count {
		t.Fatal("retry bypassed cooldown")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	next := store(t, db, f)
	r, err = next.Get(ctx, "account", ref, chat.MediaQuery{Policy: chat.LocalOnly})
	if err != nil || !r.HasAsset() {
		t.Fatal("failed refresh broke durable image", err)
	}
}
func TestCancellationAndCloseOwnTheFetch(t *testing.T) {
	db := database(t)
	f := &source{data: fixture(t), started: make(chan struct{}, 1), release: make(chan struct{})}
	s := store(t, db, f)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := s.Get(ctx, "account", chat.MediaRef{Kind: chat.Photo, ChatID: "chat", MessageID: "1"}, chat.MediaQuery{})
		done <- err
	}()
	select {
	case <-f.started:
	case <-time.After(2 * time.Second):
		t.Fatal("fetch not started")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled waiter stuck")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
