package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

// fetchOptions deliberately contains display settings, never arbitrary provider
// options or paths to configurations that may execute fastfetch command modules.
type fetchOptions struct {
	pipe       bool
	noLogo     bool
	topPadding int
	topSet     bool
}

func parseFetchOptions(args []string) (fetchOptions, error) {
	var options fetchOptions
	var logo string
	flags := flag.NewFlagSet("fetch", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&options.pipe, "pipe", false, "plain output")
	flags.StringVar(&logo, "logo", "", "none disables the logo")
	flags.IntVar(&options.topPadding, "logo-padding-top", 0, "vertical padding (0..1000)")
	if err := flags.Parse(args); err != nil {
		return fetchOptions{}, err
	}
	if flags.NArg() != 0 {
		return fetchOptions{}, errors.New("fetch accepts display flags, not positional arguments")
	}
	if logo != "" && logo != "none" {
		return fetchOptions{}, errors.New("fetch --logo accepts only none; use fastfetch directly for custom logos")
	}
	if options.topPadding < 0 || options.topPadding > 1000 {
		return fetchOptions{}, errors.New("fetch --logo-padding-top must be between 0 and 1000")
	}
	options.noLogo = logo == "none"
	flags.Visit(func(value *flag.Flag) {
		if value.Name == "logo-padding-top" {
			options.topSet = true
		}
	})
	return options, nil
}

func fetchUsage(writer io.Writer) {
	fmt.Fprintln(writer, "Usage: zarlos fetch [--pipe] [--logo none] [--logo-padding-top 0..1000]")
	fmt.Fprintln(writer, "For other options, run fastfetch directly.")
}
