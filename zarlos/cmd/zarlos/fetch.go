package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/zarldev/zarlmono/zkit/zexec"
)

// probeOutput bounds both the command and any inherited output pipe. The
// published process-group helper provides best-effort cleanup of descendants.
func probeOutput(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 100 * time.Millisecond
	zexec.StartProcessGroup(cmd)
	cmd.Cancel = func() error { return zexec.KillProcessGroup(cmd) }
	out, err := cmd.Output()
	_ = zexec.KillProcessGroup(cmd)
	return out, err
}

var ansiRE = regexp.MustCompile("\x1b\\[[0-9;]*m")

func stripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

func maxLineWidth(s string) int {
	m := 0
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, " ")
		if n := len(line); n > m {
			m = n
		}
	}
	return m
}

func termCols() int {
	if c, err := strconv.Atoi(strings.TrimSpace(os.Getenv("COLUMNS"))); err == nil && c > 0 {
		return c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, err := probeOutput(ctx, "tput", "cols"); err == nil {
		if c, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil && c > 0 {
			return c
		}
	}
	return 120
}

func centeredPad(width, total int) int {
	p := (total - width) / 2
	if p < 0 {
		return 0
	}
	return p
}

func logoWidth() int {
	b, err := os.ReadFile(homeDir() + "/.config/fastfetch/zarlcode.logo")
	if err != nil {
		return 91
	}
	return maxLineWidth(stripANSI(string(b)))
}

func infoWidth() int {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := probeOutput(ctx, "fastfetch", "--logo", "none", "--pipe")
	if err != nil {
		return 60
	}
	return maxLineWidth(stripANSI(string(out)))
}

// cmdFetch runs fastfetch with the logo and info block centered for the
// current terminal width.
func cmdFetch(args []string) int {
	options, err := parseFetchOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		fetchUsage(os.Stdout)
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "fetch: %v\n", err)
		fetchUsage(os.Stderr)
		return 2
	}
	cols := termCols()
	argv := []string{
		"--logo-padding-left", strconv.Itoa(centeredPad(logoWidth(), cols)),
		"--key-padding-left", strconv.Itoa(centeredPad(infoWidth(), cols)),
	}
	if options.pipe {
		argv = append(argv, "--pipe")
	}
	if options.noLogo {
		argv = append(argv, "--logo", "none")
	}
	if options.topSet {
		argv = append(argv, "--logo-padding-top", strconv.Itoa(options.topPadding))
	}
	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signalCtx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "fastfetch", argv...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.WaitDelay = time.Second
	zexec.StartProcessGroup(cmd)
	cmd.Cancel = func() error { return zexec.KillProcessGroup(cmd) }
	runErr := cmd.Run()
	cleanupErr := zexec.KillProcessGroup(cmd)
	if errors.Is(cleanupErr, syscall.ESRCH) || errors.Is(cleanupErr, os.ErrProcessDone) {
		cleanupErr = nil
	}
	if err := errors.Join(runErr, cleanupErr); err != nil {
		fmt.Fprintf(os.Stderr, "fastfetch: %v\n", err)
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		return 1
	}
	return 0
}
