package app_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/app"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestRuntimeDemoTempCleanup(t *testing.T) {
	r, err := app.Build(t.Context(), app.Config{Demo: true, NoMPRIS: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := r.DataDir
	if _, err := os.Stat(filepath.Join(dir, "library.sqlite")); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("temporary profile retained: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeExplicitDirAndLock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "profile")
	cfg := app.Config{Demo: true, DataDir: dir, NoMPRIS: true}
	r, err := app.Build(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := app.Build(t.Context(), cfg); err == nil {
		_ = other.Close()
		t.Fatal("second instance acquired lock")
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("explicit profile removed: %v", err)
	}
	again, err := app.Build(t.Context(), cfg)
	if err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeInvalidConfigurationBeforeProfile(t *testing.T) {
	for _, cfg := range []app.Config{
		{Demo: true, Artwork: music.ArtworkPolicy{MaxEntries: -1}},
		{LibraryRedirectURI: "https://example.com/callback", NoMPRIS: true},
	} {
		dir := filepath.Join(t.TempDir(), "must-not-exist")
		cfg.DataDir = dir
		if r, err := app.Build(t.Context(), cfg); err == nil {
			_ = r.Close()
			t.Fatal("invalid config accepted")
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("invalid config created profile: %v", err)
		}
	}
}

func TestRuntimeStoreFailureReleasesLock(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "library.sqlite"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := app.Config{Demo: true, DataDir: dir, NoMPRIS: true}
	if r, err := app.Build(t.Context(), cfg); err == nil {
		_ = r.Close()
		t.Fatal("store unexpectedly opened")
	}
	if err := os.Remove(filepath.Join(dir, "library.sqlite")); err != nil {
		t.Fatal(err)
	}
	r, err := app.Build(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}
