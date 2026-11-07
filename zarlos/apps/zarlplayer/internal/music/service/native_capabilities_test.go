package service_test

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type nativeCapabilitiesEngine struct {
	*fixtureEngine
	savedCalls atomic.Int32
	restores   int
	secret     string
}

func (e *nativeCapabilitiesEngine) Restore(_ context.Context, secret string) error {
	e.restores++
	e.secret = secret
	e.mu.Lock()
	e.state = music.Playback{Ready: true, Account: "a"}
	e.mu.Unlock()
	return nil
}
func (e *nativeCapabilitiesEngine) Discover(context.Context) ([]music.Playlist, error) {
	return []music.Playlist{{ID: "spotify:playlist:0123456789012345678901"}}, nil
}
func (e *nativeCapabilitiesEngine) CheckVersion(context.Context, string) (string, error) {
	return "native-version", nil
}
func (e *nativeCapabilitiesEngine) DiscoverSaved(context.Context, string) ([]music.SavedItem, error) {
	e.savedCalls.Add(1)
	return nil, nil
}

type accountBoundNativeCapabilitiesEngine struct {
	*nativeCapabilitiesEngine
	expected string
}

func (e *accountBoundNativeCapabilitiesEngine) PasswordlessSession() bool { return true }
func (e *accountBoundNativeCapabilitiesEngine) RestoreAutomaticForAccount(_ context.Context, account string) error {
	e.expected = account
	e.mu.Lock()
	e.state = music.Playback{Ready: true, Account: account}
	e.mu.Unlock()
	return nil
}

type nativeKeyring struct {
	lookups int
	secret  string
}

func (k *nativeKeyring) Lookup(context.Context, string) (string, error) {
	k.lookups++
	return k.secret, nil
}
func (*nativeKeyring) Store(context.Context, string, string) error { return nil }

type nativeSavedAccess struct{ calls chan string }

func (a *nativeSavedAccess) DiscoverSaved(_ context.Context, account, kind string) ([]music.SavedItem, error) {
	a.calls <- account + ":" + kind
	return nil, nil
}
func (*nativeSavedAccess) Close() error { return nil }
func newNativeService(t *testing.T, engine service.Engine, account string) (*service.Service, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := library.Open(filepath.Join(dir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	s := service.New(t.Context(), store, engine, dir, account)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, dir
}
func assertNativeCapabilities(t *testing.T, e *nativeCapabilitiesEngine) {
	t.Helper()
	lists, err := e.Discover(t.Context())
	if err != nil || len(lists) != 1 {
		t.Fatalf("native discovery: %v %v", lists, err)
	}
	version, err := e.CheckVersion(t.Context(), lists[0].ID)
	if err != nil || version != "native-version" {
		t.Fatalf("native version: %q %v", version, err)
	}
}
func TestSavedLibraryPreservesNativeStartupCapabilities(t *testing.T) {
	native := &nativeCapabilitiesEngine{fixtureEngine: &fixtureEngine{}}
	s, dir := newNativeService(t, native, "")
	key := &nativeKeyring{secret: "unlock value"}
	path := filepath.Join(dir, "credentials", "session.enc")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("encrypted fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	s.EnableDesktopKeyring(key)
	api := &nativeSavedAccess{calls: make(chan string, 2)}
	if err := s.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	if native.restores != 1 || native.secret != key.secret || key.lookups != 1 || s.Snapshot().Account != "a" {
		t.Fatalf("native restore: restores=%d secret=%q lookups=%d state=%+v", native.restores, native.secret, key.lookups, s.Snapshot())
	}
	assertNativeCapabilities(t, native)
	if _, err := s.SavedCollections(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for len(got) < 2 {
		select {
		case call := <-api.calls:
			got[call] = true
		case <-time.After(3 * time.Second):
			t.Fatalf("saved API calls: %v", got)
		}
	}
	if !got["a:artists"] || !got["a:albums"] || native.savedCalls.Load() != 0 {
		t.Fatalf("saved routing: calls=%v native=%d", got, native.savedCalls.Load())
	}
}
func TestAPIEnabledNativeAccountBoundCapabilities(t *testing.T) {
	native := &accountBoundNativeCapabilitiesEngine{nativeCapabilitiesEngine: &nativeCapabilitiesEngine{fixtureEngine: &fixtureEngine{}}}
	s, dir := newNativeService(t, native, "a")
	if err := s.EnableSavedLibrary(&nativeSavedAccess{calls: make(chan string, 2)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	if native.expected != "a" || native.restores != 0 || s.Snapshot().Account != "a" || service.LastAccount(dir) != "a" {
		t.Fatalf("account restore: expected=%q state=%+v", native.expected, s.Snapshot())
	}
	assertNativeCapabilities(t, native.nativeCapabilitiesEngine)
}
