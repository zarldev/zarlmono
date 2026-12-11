package main_test

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/cli"
)

func runCLI(t *testing.T, args ...string) (int, string) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = read.Close() }()
	defer func() { _ = write.Close() }()
	originalFD, err := syscall.Dup(int(os.Stderr.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Close(originalFD) }()
	if err := syscall.Dup2(int(write.Fd()), int(os.Stderr.Fd())); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Dup2(originalFD, int(os.Stderr.Fd())) }()
	code := cli.Run(t.Context(), args)
	if err := syscall.Dup2(originalFD, int(os.Stderr.Fd())); err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}
	return code, string(output)
}

func TestInvalidArtworkBudgetFailsBeforeOpeningProfile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		flag    string
		value   string
		message string
	}{
		{"negative MiB", "--artwork-cache-mib", "-1", "artwork cache size must be 0 (default) or 16..8192 MiB"},
		{"small MiB", "--artwork-cache-mib", "15", "artwork cache limits must be 16..8192 MiB and 1..65536 entries"},
		{"large MiB", "--artwork-cache-mib", "8193", "artwork cache size must be 0 (default) or 16..8192 MiB"},
		{"negative entries", "--artwork-cache-entries", "-1", "artwork cache limits must be 16..8192 MiB and 1..65536 entries"},
		{"large entries", "--artwork-cache-entries", "65537", "artwork cache limits must be 16..8192 MiB and 1..65536 entries"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := filepath.Join(t.TempDir(), "unopened")
			code, output := runCLI(t, "--data-dir", profile, tc.flag, tc.value)
			if code != 1 || !strings.Contains(output, tc.message) {
				t.Fatalf("Run() = (%d, %q), want exit 1 and %q", code, output, tc.message)
			}
			if _, err := os.Stat(profile); !os.IsNotExist(err) {
				t.Fatalf("invalid budget opened profile: stat error = %v", err)
			}
		})
	}
}

func TestCLIParseAndHelpDoNotOpenProfile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		code    int
		message string
	}{
		{"help", []string{"--help"}, 0, "Usage of zarlplayer:"},
		{"unknown flag", []string{"--unknown"}, 2, "flag provided but not defined: -unknown"},
		{"invalid integer", []string{"--artwork-cache-mib=bad"}, 2, "invalid value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := filepath.Join(t.TempDir(), "unopened")
			args := append([]string{"--data-dir", profile}, tc.args...)
			code, output := runCLI(t, args...)
			if code != tc.code || !strings.Contains(output, tc.message) {
				t.Fatalf("Run() = (%d, %q), want exit %d and %q", code, output, tc.code, tc.message)
			}
			if _, err := os.Stat(profile); !os.IsNotExist(err) {
				t.Fatalf("parse/help opened profile: stat error = %v", err)
			}
		})
	}
}
