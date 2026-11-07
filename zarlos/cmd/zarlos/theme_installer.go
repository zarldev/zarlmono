package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/zarldev/zarlmono/zkit/zexec"
)

// The installer and its input files are versioned together. No executable is
// selected from HOME or from an external development checkout.
//
//go:embed theme_assets
var bundledTheme embed.FS

func installTheme(dryRun bool) error {
	assets, err := fs.Sub(bundledTheme, "theme_assets")
	if err != nil {
		return err
	}
	directory, err := os.MkdirTemp("", "zarlos-theme-")
	if err != nil {
		return err
	}
	if err := os.CopyFS(directory, assets); err != nil {
		return errors.Join(err, os.RemoveAll(directory))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	args := []string{"--noprofile", "--norc", filepath.Join(directory, "install-night-instrument-cli.sh")}
	if dryRun {
		args = append(args, "--dry-run")
	}
	command := exec.CommandContext(ctx, "bash", args...)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	command.Env = append(os.Environ(), "BASH_ENV=/dev/null", "ENV=/dev/null")
	command.WaitDelay = time.Second
	zexec.StartProcessGroup(command)
	command.Cancel = func() error { return zexec.KillProcessGroup(command) }
	err = command.Run()
	cleanupErr := zexec.KillProcessGroup(command)
	if errors.Is(cleanupErr, syscall.ESRCH) || errors.Is(cleanupErr, os.ErrProcessDone) {
		cleanupErr = nil
	}
	return errors.Join(err, cleanupErr, os.RemoveAll(directory))
}
