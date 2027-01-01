//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package recovery_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/recovery"
)

const (
	interruptedSnapshotExit = 77
	partialSnapshot         = `{"version":1,"tabs":[`
)

func TestInterruptedSnapshot(t *testing.T) {
	config, workspace := t.TempDir(), t.TempDir()
	committed := recovery.State{
		Tabs:      []recovery.Tab{{ID: "saved-session", Draft: "private α"}, {Draft: "second draft"}},
		Active:    1,
		Sidebar:   240,
		Inspector: 430,
	}
	func() {
		store, err := recovery.Open(config, workspace)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if err := store.Save(committed); err != nil {
			t.Fatal(err)
		}
	}()
	snapshot := recoverySnapshotPath(t, config)
	before, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(filepath.Dir(snapshot), "pending")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestInterruptedSnapshotWriter$", "--", workspace)
	cmd.Dir = config
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != interruptedSnapshotExit {
		t.Fatalf("writer did not reach abrupt exit: %v (context: %v)\n%s", err, ctx.Err(), output)
	}
	if data, err := os.ReadFile(pending); err != nil || string(data) != partialSnapshot {
		t.Fatalf("interrupted staging file = %q, %v", data, err)
	}
	if after, err := os.ReadFile(snapshot); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("interruption changed committed snapshot: %q, %v", after, err)
	}

	// The crashed process never closed the store. Reopening must both reacquire
	// its lock and recover the committed state, not the partial staging file.
	store, err := recovery.Open(config, workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	assertRecoveredState(t, store, committed)
	updated := committed
	updated.Tabs = []recovery.Tab{{ID: "saved-session", Draft: "edited after recovery"}}
	updated.Active = 0
	if err := store.Save(updated); err != nil {
		t.Fatal(err)
	}
	assertRecoveredState(t, store, updated)
	if _, err := os.Stat(pending); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale pending file after replacement: %v", err)
	}
}

func assertRecoveredState(t *testing.T, store *recovery.Store, want recovery.State) {
	t.Helper()
	got, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Tabs, want.Tabs) || got.Active != want.Active || got.Sidebar != want.Sidebar ||
		got.Inspector != want.Inspector || got.Expanded != want.Expanded {
		t.Fatalf("recovered state = %+v, want %+v", got, want)
	}
}

func recoverySnapshotPath(t *testing.T, config string) string {
	t.Helper()
	snapshots, err := filepath.Glob(filepath.Join(config, "zarlcode-desktop", "recovery", "*", "window.json"))
	if err != nil || len(snapshots) != 1 {
		t.Fatalf("snapshot files: %v, %v", snapshots, err)
	}
	return snapshots[0]
}

func TestInterruptedSnapshotWriter(t *testing.T) {
	if len(os.Args) != 4 || os.Args[2] != "--" {
		t.Skip("subprocess fixture")
	}
	config, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(filepath.Dir(recoverySnapshotPath(t, config)), "pending")
	store, err := recovery.Open(config, os.Args[3])
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// Inject a partial staging file while holding the real store lock. A kill
	// timed against Save's write/rename window would be scheduler-dependent.
	if err := os.WriteFile(pending, []byte(partialSnapshot), 0600); err != nil {
		t.Fatal(err)
	}
	os.Exit(interruptedSnapshotExit) // Bypass all cleanup, including Close.
}
