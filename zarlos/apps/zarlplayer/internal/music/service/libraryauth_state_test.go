package service_test

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSavedLibraryGrantRequiredState(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
	}{{"direct", libraryauth.ErrOAuthRequired}, {"wrapped", fmt.Errorf("grant unavailable: %w", libraryauth.ErrOAuthRequired)}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := newSavedMigrationStore(t)
				native := newSavedMigrationEngine("native")
				s := newSavedMigrationService(t, store, native, "native")
				cached := []music.SavedItem{{ID: catalogFixtureArtist, Name: "Cached"}}
				for _, kind := range []string{"artists", "albums"} {
					if err := store.PutSavedCatalog(t.Context(), "native", kind, cached, time.Now().Add(-time.Hour)); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.EnableSavedLibrary(&catalogAuthMigrationAccess{failure: tc.cause}); err != nil {
					t.Fatal(err)
				}
				initial := catalogAuthMigrationResult(t, s)
				catalogAuthMigrationWait(t, initial.Updated)
				got := catalogAuthMigrationState(t, s)
				const prompt = "authorization required (m → Authorize saved library)"
				if got.ArtistState != prompt || got.AlbumState != prompt {
					t.Fatalf("grant states: artist=%q album=%q", got.ArtistState, got.AlbumState)
				}
				if len(got.Artists) != 1 || got.Artists[0].Name != "Cached" || len(got.Albums) != 1 || got.Albums[0].Name != "Cached" {
					t.Fatalf("cached memberships lost: %+v", got)
				}
			})
		})
	}
}
