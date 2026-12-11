package main_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/zexec"
)

func buildCLI(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "zarlos")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, ".")
	build.WaitDelay = 100 * time.Millisecond
	zexec.StartProcessGroup(build)
	build.Cancel = func() error { return zexec.KillProcessGroup(build) }
	build.Env = append(os.Environ(), "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		_ = zexec.KillProcessGroup(build)
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	_ = zexec.KillProcessGroup(build)
	return binary
}

func runCLI(t *testing.T, binary, home, path string, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.WaitDelay = 100 * time.Millisecond
	zexec.StartProcessGroup(cmd)
	cmd.Cancel = func() error { return zexec.KillProcessGroup(cmd) }
	cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+path, "COLUMNS=80")
	out, err := cmd.CombinedOutput()
	_ = zexec.KillProcessGroup(cmd)
	if err == nil {
		return 0, string(out)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("run CLI: %v: %s", err, out)
	}
	return exit.ExitCode(), string(out)
}

func TestSubprocessExit(t *testing.T) {
	binary := buildCLI(t)
	for _, tc := range []struct {
		name, command, script string
		wantCode              int
		wantText              string
	}{
		{"fetch missing", "fetch", "", 1, "fastfetch:"},
		{"fetch failure", "fetch", "#!/bin/sh\ncase \"$1\" in --logo) exit 0;; esac\necho child-error >&2\nexit 17\n", 17, "child-error"},
		{"fetch success", "fetch", "#!/bin/sh\ncase \"$1\" in --logo) echo info; exit 0;; esac\nprintf '%s\\n' \"$@\"\n", 0, "--key-padding-left"},
		{"theme missing", "theme", "", 1, "theme:"},
		{"theme failure", "theme", "#!/bin/sh\necho installer-error >&2\nexit 23\n", 23, "installer-error"},
		{"theme success", "theme", "#!/bin/sh\necho fixture-installed\n", 0, "fixture-installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, path := t.TempDir(), t.TempDir()
			if tc.script != "" {
				target := filepath.Join(path, "fastfetch")
				if tc.command == "theme" {
					target = filepath.Join(path, "bash")
				}
				if err := os.WriteFile(target, []byte(tc.script), 0755); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{tc.command}
			if tc.command == "fetch" {
				args = append(args, "--pipe")
			}
			code, out := runCLI(t, binary, home, path, args...)
			if code != tc.wantCode || !strings.Contains(out, tc.wantText) {
				t.Fatalf("exit=%d output=%q; want exit=%d and %q", code, out, tc.wantCode, tc.wantText)
			}
		})
	}
}

func TestReadOnlyCommands(t *testing.T) {
	binary := buildCLI(t)
	for _, tc := range []struct {
		name    string
		args    []string
		prepare func(t *testing.T, home, path string)
		code    int
		text    string
	}{
		{name: "help", args: []string{"--help"}, text: "Usage: zarlos <command>"},
		{name: "version fallback", args: []string{"version"}, text: "v0.1.0"},
		{name: "version fixture", args: []string{"version"}, text: "v8.9.0", prepare: func(t *testing.T, home, _ string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Join(home, ".zarlos"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, ".zarlos", "version"), []byte("8.9.0\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "palette", args: []string{"palette"}, text: "\x1b[0m\n"},
		{name: "health missing", args: []string{"health"}, code: 1, text: "problem(s)"},
		{name: "health fixture", args: []string{"health"}, text: "14 ok, 0 problem(s)", prepare: func(t *testing.T, home, path string) {
			t.Helper()
			for _, tool := range []string{"fastfetch", "bat", "delta", "fzf", "eza", "btop", "ghostty", "fc-list", "systemctl"} {
				body := "#!/bin/sh\nexit 0\n"
				if tool == "fc-list" {
					body = "#!/bin/sh\necho 'JetBrainsMono Nerd Font Mono'\n"
				}
				if err := os.WriteFile(filepath.Join(path, tool), []byte(body), 0755); err != nil {
					t.Fatal(err)
				}
			}
			for _, file := range []string{".config/fastfetch/config.jsonc", ".config/bat/config", ".config/delta/themes.gitconfig", ".config/btop/btop.conf", ".bashrc.d/night-instrument-cli.sh"} {
				file = filepath.Join(home, file)
				if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, path := t.TempDir(), t.TempDir()
			if tc.prepare != nil {
				tc.prepare(t, home, path)
			}
			code, out := runCLI(t, binary, home, path, tc.args...)
			if code != tc.code || !strings.Contains(out, tc.text) {
				t.Fatalf("exit=%d output=%q; want exit=%d and %q", code, out, tc.code, tc.text)
			}
		})
	}
}

func TestFetchProbeDeadline(t *testing.T) {
	binary := buildCLI(t)
	path := t.TempDir()
	// The probe's direct child blocks; the fetch itself succeeds after cancellation.
	script := "#!/bin/sh\nif [ \"$1\" = --logo ]; then exec /bin/sleep 30; fi\necho fetch-complete\n"
	if err := os.WriteFile(filepath.Join(path, "fastfetch"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	code, out := runCLI(t, binary, t.TempDir(), path, "fetch")
	if code != 0 || !strings.Contains(out, "fetch-complete") {
		t.Fatalf("fetch after probe deadline: exit=%d %q", code, out)
	}
}

func TestFetchInheritedProbePipe(t *testing.T) {
	binary := buildCLI(t)
	path := t.TempDir()
	// A short-lived grandchild inherits stdout after the probe exits. It has
	// a finite lifetime even if the process-group cleanup is unavailable.
	script := "#!/bin/sh\nif [ \"$1\" = --logo ]; then /bin/sleep 2 & exit 0; fi\necho fetch-complete\n"
	if err := os.WriteFile(filepath.Join(path, "fastfetch"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	code, out := runCLI(t, binary, t.TempDir(), path, "fetch")
	if code != 0 || !strings.Contains(out, "fetch-complete") || time.Since(start) >= time.Second {
		t.Fatalf("inherited probe pipe: exit=%d elapsed=%s output=%q", code, time.Since(start), out)
	}
}
