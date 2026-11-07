package service_test

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestSavedLibraryExplicitIdentityAndProvider(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		native := newSavedMigrationEngine("native")
		s := newSavedMigrationService(t, store, native, "native")
		api := &catalogAuthMigrationAccess{failure: libraryauth.ErrOAuthRequired}
		if err := s.EnableSavedLibrary(api); err != nil {
			t.Fatal(err)
		}
		calls, authorized, _, _ := api.snapshot()
		if len(calls) != 0 || len(authorized) != 0 {
			t.Fatal("eager access")
		}
		if err := s.AuthorizeSavedLibrary(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		calls, authorized, _, _ = api.snapshot()
		if len(authorized) != 1 || authorized[0] != "native" || len(calls) != 0 {
			t.Fatalf("unexpected access: %v %v", calls, authorized)
		}
		initial := catalogAuthMigrationResult(t, s)
		catalogAuthMigrationWait(t, initial.Updated)
		got := catalogAuthMigrationState(t, s)
		if !strings.Contains(got.ArtistState, "authorization required (m → Authorize saved library)") || !strings.Contains(got.AlbumState, "authorization required (m → Authorize saved library)") {
			t.Fatalf("grant state: %+v", got)
		}
		if native.count("artists") != 0 || native.count("albums") != 0 {
			t.Fatal("native discovery used")
		}
		calls, _, _, _ = api.snapshot()
		if len(calls) != 2 {
			t.Fatalf("API calls = %v", calls)
		}
	})
}
func TestSavedLibraryDisconnectedAndCloseJoins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		native := newSavedMigrationEngine("different")
		s := newSavedMigrationService(t, store, native, "native")
		api := &catalogAuthMigrationAccess{}
		if err := s.EnableSavedLibrary(api); err != nil {
			t.Fatal(err)
		}
		if err := s.AuthorizeSavedLibrary(t.Context(), nil); !errors.Is(err, service.ErrLibraryNotConnected) {
			t.Fatalf("identity: %v", err)
		}
		got, err := s.SavedCollections(t.Context())
		if !errors.Is(err, service.ErrLibraryNotConnected) || got.ArtistState != "" {
			t.Fatalf("disconnected: %+v %v", got, err)
		}
		calls, authorized, _, _ := api.snapshot()
		if len(calls)+len(authorized) != 0 {
			t.Fatal("mismatched account touched API")
		}
		native.mu.Lock()
		native.state.Account = "native"
		native.mu.Unlock()
		api.mu.Lock()
		api.started = make(chan string, 2)
		release := make(chan struct{})
		api.release = release
		api.mu.Unlock()
		if _, err = s.SavedCollections(t.Context()); err != nil {
			t.Fatal(err)
		}
		<-api.started
		<-api.started
		done := make(chan error, 1)
		go func() { done <- s.Close() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("close did not join")
		}
		_, _, closed, returned := api.snapshot()
		if !closed || !returned {
			t.Fatalf("access closed=%t workers returned=%t", closed, returned)
		}
	})
}
func TestSavedLibraryVerifiedItemsUseNativeAccountCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := newSavedMigrationStore(t)
		native := newSavedMigrationEngine("native")
		s := newSavedMigrationService(t, store, native, "native")
		api := &catalogAuthMigrationAccess{}
		if err := s.EnableSavedLibrary(api); err != nil {
			t.Fatal(err)
		}
		initial := catalogAuthMigrationResult(t, s)
		catalogAuthMigrationWait(t, initial.Updated)
		got := catalogAuthMigrationState(t, s)
		if len(got.Artists) != 1 || got.Artists[0].Name != "verified" || got.ArtistState != "ready" {
			t.Fatalf("verified cache: %+v", got)
		}
		calls, _, _, _ := api.snapshot()
		if len(calls) != 2 || (calls[0] != "native:artists" && calls[1] != "native:artists") {
			t.Fatalf("wrong account: %v", calls)
		}
		saved, checked, err := store.SavedCatalog(t.Context(), "native", "artists")
		if err != nil || checked.IsZero() || len(saved) != 1 {
			t.Fatalf("native account cache: %+v %v %v", saved, checked, err)
		}
	})
}
