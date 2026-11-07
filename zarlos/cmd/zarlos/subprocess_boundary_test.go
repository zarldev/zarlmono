package main_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFetchDisplayOptionsRejectExecutionConfiguration(t *testing.T) {
	binary := buildCLI(t)
	for _, args := range [][]string{
		{"--config", "/tmp/arbitrary.jsonc"},
		{"--structure", "Command"},
		{"--logo", "/tmp/arbitrary-logo"},
		{"--logo-padding-top", "-1"},
		{"--logo-padding-top", "1001"},
		{"--logo-padding-top", "1;echo command"},
		{"positional"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, output := runCLI(t, binary, t.TempDir(), t.TempDir(), append([]string{"fetch"}, args...)...)
			if code != 2 || !strings.Contains(output, "Usage: zarlos fetch") || strings.Contains(output, "fastfetch:") {
				t.Fatalf("invalid display options reached the subprocess: exit=%d output=%q", code, output)
			}
		})
	}
}

func TestFetchDisplayOptionsUseCanonicalArguments(t *testing.T) {
	binary := buildCLI(t)
	path := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = --logo ]; then exit 0; fi\nprintf '%s\\n' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(path, "fastfetch"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	code, output := runCLI(t, binary, t.TempDir(), path, "fetch", "--pipe", "--logo", "none", "--logo-padding-top", "007")
	if code != 0 || !strings.Contains(output, "--pipe\n") || !strings.Contains(output, "--logo\nnone\n") || !strings.Contains(output, "--logo-padding-top\n7\n") {
		t.Fatalf("display arguments: exit=%d output=%q", code, output)
	}
}

func TestThemeUsesAndRemovesOwnedBundle(t *testing.T) {
	binary := buildCLI(t)
	home, path := t.TempDir(), t.TempDir()
	// This interpreter fixture inspects, but never runs, the staged installer.
	script := `#!/bin/sh
set -eu
[ "$1" = --noprofile ]
[ "$2" = --norc ]
[ "$4" = --dry-run ]
[ "$BASH_ENV" = /dev/null ]
[ "$ENV" = /dev/null ]
root=${3%/*}
[ -f "$3" ]
for file in bat/config bat/night-instrument.tmTheme delta/themes.gitconfig shell/night-instrument-cli.sh btop/night-instrument.theme btop/btop.conf fastfetch/config.jsonc fastfetch/zarlcode.logo; do
    [ -f "$root/night-instrument-theme/cli/$file" ]
done
printf '%s\n' "$root"
`
	if err := os.WriteFile(filepath.Join(path, "bash"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	code, output := runCLI(t, binary, home, path, "theme", "--dry-run")
	if code != 0 {
		t.Fatalf("stage theme: exit=%d output=%q", code, output)
	}
	directory := strings.TrimSpace(output)
	if !strings.HasPrefix(filepath.Base(directory), "zarlos-theme-") {
		t.Fatalf("installer did not use its owned bundle: %q", directory)
	}
	if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staged theme not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run fixture modified profile: %v", err)
	}
}

func TestHelperSubcommandHelpAndThemeArgumentValidation(t *testing.T) {
	binary := buildCLI(t)
	for _, command := range []string{"fetch", "theme"} {
		code, output := runCLI(t, binary, t.TempDir(), t.TempDir(), command, "--help")
		if code != 0 || !strings.Contains(output, "Usage: zarlos "+command) {
			t.Fatalf("%s help: exit=%d output=%q", command, code, output)
		}
	}
	code, output := runCLI(t, binary, t.TempDir(), t.TempDir(), "theme", "--unknown")
	if code != 2 || !strings.Contains(output, "Usage: zarlos theme") {
		t.Fatalf("theme argument validation: exit=%d output=%q", code, output)
	}
}
