package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
)

// cmdTheme re-applies the Night Instrument CLI theme.
func cmdTheme(args []string) int {
	flags := flag.NewFlagSet("theme", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dryRun := flags.Bool("dry-run", false, "preview theme changes without installing")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stdout, "Usage: zarlos theme [--dry-run]")
		return 0
	}
	if err != nil || flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "Usage: zarlos theme [--dry-run]")
		return 2
	}
	if err := installTheme(*dryRun); err != nil {
		fmt.Fprintf(os.Stderr, "theme: %v\n", err)
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		return 1
	}
	return 0
}
