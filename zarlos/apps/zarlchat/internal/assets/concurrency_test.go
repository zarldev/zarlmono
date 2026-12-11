package assets_test

import (
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

func TestConcurrentReadersShareOneProviderFetch(t *testing.T) {
	db := database(t)
	f := &source{data: fixture(t), started: make(chan struct{}, 1), release: make(chan struct{})}
	s := store(t, db, f)
	ref := chat.MediaRef{Kind: chat.Photo, ChatID: "chat", MessageID: "same"}
	start := make(chan struct{})
	results := make(chan bool, 16)
	var wg sync.WaitGroup
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
		wg.Wait()
	}()
	ctx := t.Context()
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r, err := s.Get(ctx, "account", ref, chat.MediaQuery{})
			results <- err == nil && r.HasAsset()
		}()
	}
	close(start)
	select {
	case <-f.started:
	case <-time.After(2 * time.Second):
		t.Fatal("provider not started")
	}
	close(f.release)
	wg.Wait()
	close(results)
	for ok := range results {
		if !ok {
			t.Fatal("a joined reader lost the prepared result")
		}
	}
	f.mu.Lock()
	calls := f.calls
	f.mu.Unlock()
	if calls != 1 {
		t.Fatalf("provider fetches=%d", calls)
	}
}
func TestInvalidateCancelsFlightAndDoesNotResurrectPixels(t *testing.T) {
	db := database(t)
	f := &source{data: fixture(t), started: make(chan struct{}, 1), release: make(chan struct{})}
	s := store(t, db, f)
	ref := chat.MediaRef{Kind: chat.Photo, ChatID: "chat", MessageID: "removed"}
	done := make(chan struct{})
	ctx := t.Context()
	go func() { defer close(done); _, _ = s.Get(ctx, "account", ref, chat.MediaQuery{}) }()
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
		<-done
	}()
	select {
	case <-f.started:
	case <-time.After(2 * time.Second):
		t.Fatal("provider not started")
	}
	if err := s.Invalidate(ctx, "account", ref); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("invalidated request did not stop")
	}
	r, err := s.Get(ctx, "account", ref, chat.MediaQuery{Policy: chat.LocalOnly})
	if err != nil || r.HasAsset() {
		t.Fatal("invalidated asset resurrected", err)
	}
}
func TestMissingAvatarIsCachedAcrossRestart(t *testing.T) {
	db := database(t)
	f := &source{err: chat.MediaError{Code: "not-found", Message: "Profile picture unavailable", RetryAt: time.Now().Add(5 * time.Minute)}}
	s := store(t, db, f)
	ref := chat.MediaRef{Kind: chat.Avatar, PersonID: "person"}
	r, err := s.Get(t.Context(), "account", ref, chat.MediaQuery{})
	if err != nil || r.HasAsset() {
		t.Fatal("missing avatar became a picture", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	next := store(t, db, f)
	r, err = next.Get(t.Context(), "account", ref, chat.MediaQuery{})
	if err != nil || r.HasAsset() || f.calls != 1 {
		t.Fatal("negative avatar caused repeat provider calls", err)
	}
}
