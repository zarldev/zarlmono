package main_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/flock"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
)

func TestCreateInvalidLibraryRedirectCleansUpOnShutdown(t *testing.T) {
	dir := t.TempDir()
	code, output := runCLI(t,
		"--data-dir", dir, "--no-mpris",
		"--library-redirect-uri", "https://example.com/library/oauth/callback",
	)
	if code != 1 || !strings.Contains(output, "library") || !strings.Contains(output, "redirect") {
		t.Fatalf("Run() = (%d, %q), want invalid library redirect error", code, output)
	}

	// These checks run in the same process: process exit cannot conceal a leaked lock.
	lock := flock.New(filepath.Join(dir, "player.lock"))
	locked, err := lock.TryLock()
	if err != nil || !locked {
		t.Fatalf("instance lock not released: locked=%v err=%v", locked, err)
	}
	t.Cleanup(func() { _ = lock.Close() })

	store, err := library.Open(filepath.Join(dir, "library.sqlite"))
	if err != nil {
		t.Fatalf("reopen library after shutdown: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close reopened library: %v", err)
	}
}
