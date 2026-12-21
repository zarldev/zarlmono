// Package zarlcode is the entry layer for the zarlcode TUI: it parses
// argv, dispatches operational subcommands, and hands the interactive
// launch to the zapp lifecycle harness. The application itself lives in
// zarlcode/tui (services + bubbletea model); subcommands live in
// zarlcode/cli. The thin package main in zarlcode/cmd calls Main.
//
// Usage:
//
//	cd /path/to/project && go run ./zarlcode/cmd  # operate on the cwd
//	go run ./zarlcode/cmd -continue               # resume the last session
package zarlcode

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/cli"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/home"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zarlcode/version"
	"github.com/zarldev/zarlmono/zkit/agent/sandbox"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/zapp"
)

// Main is the entrypoint for zarlcode. Operational subcommands run
// before any flag parsing or TUI setup and never return to the launch
// path; the interactive launch is handed to the zapp harness, which
// owns signal handling, panic recovery, and deterministic shutdown.
func Main() {
	// Sandbox shim first — before subcommands, flags, anything. When this
	// process is the re-exec'd child of a sandboxed shell command,
	// ExecShim applies the kernel policy and execs the real command in
	// place of the TUI; in a normal launch it's a no-op.
	sandbox.ExecShim()

	// Subcommands short-circuit. --askpass is the sudo SUDO_ASKPASS shim
	// (returns to exit cleanly); the rest are operational helpers that
	// exit with their own status code.
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "--askpass":
			cli.RunAskpassClient(os.Args[2:])
			return
		case "doctor":
			os.Exit(cli.RunDoctor(os.Args[2:], os.Stdout, os.Stderr))
		case "init":
			os.Exit(cli.RunInit(os.Stdout))
		case "keys":
			os.Exit(cli.RunKeys(os.Args[2:], os.Stdout))
		case "upgrade":
			os.Exit(cli.RunUpgrade(os.Args[2:], os.Stdout))
		case "quick-ask":
			os.Exit(cli.RunQuickAsk(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
		}
	}

	envFile := flag.String("env", "", "path to a .env file to load before reading config")
	agentName := flag.String("agent", "", "named agent to start with (loaded from agents/<name>.md)")
	resumeFlag := flag.Bool(
		"continue",
		false,
		"resume the previous session in this workspace (from ~/.zarlcode/state.db)",
	)
	versionFlag := flag.Bool("version", false, "print the build version and exit")
	headlessFlag := flag.Bool(
		"headless",
		false,
		"run one task to completion without a TUI; record result to state.db headless_runs and exit",
	)
	promptFile := flag.String(
		"prompt-file",
		"",
		"path to a file containing the task prompt (for --headless)",
	)
	promptText := flag.String(
		"prompt-text",
		"",
		"initial task for the interactive session or --headless (mutually exclusive with --prompt-file)",
	)
	promptProfileFlag := flag.String(
		"prompt-profile",
		"compact",
		"embedded BUILD prompt profile: compact (default) or standard rollback; full user overrides still win",
	)
	reportFile := flag.String(
		"report-file",
		"",
		"write one JSON cold-start report after a headless run",
	)
	maxIterFlag := flag.Int(
		"max-iter",
		0,
		"override MaxIterations for the headless task (0 = use config default)",
	)
	pprofAddr := flag.String(
		"pprof",
		"",
		"serve Go pprof and runtime metrics at this address (for example 127.0.0.1:6060)",
	)
	traceFile := flag.String(
		"trace",
		"",
		"write a Go execution trace to this file until zarlcode exits",
	)
	rateCardFile := flag.String("rate-card", "", "explicit local rate-card JSON for the initial target only (not persisted; relative to cwd; no ~ or environment expansion)")
	var protocol llm.ModelProtocol
	flag.Func("protocol", "runtime LiteLLM protocol: chat_completions, responses, anthropic_messages, or generate_content", func(raw string) error {
		// The CLI names the Anthropic protocol explicitly; the shared enum
		// calls it messages. Do not accept unknown or the internal spelling.
		switch raw {
		case "anthropic_messages":
			protocol = llm.ModelProtocols.PROTOCOLMESSAGES
			return nil
		case llm.ModelProtocols.PROTOCOLUNKNOWN.String(), llm.ModelProtocols.PROTOCOLMESSAGES.String():
			return fmt.Errorf("%w: %q", llm.ErrParseModelProtocol, raw)
		}
		parsed, err := llm.ParseModelProtocol(raw)
		if err != nil {
			return fmt.Errorf("protocol: %w", err)
		}
		protocol = parsed
		return nil
	})
	flag.Parse()
	promptProfile, err := engine.ParsePromptProfile(*promptProfileFlag)
	if err != nil || !promptProfile.IsValid() {
		fmt.Fprintf(os.Stderr, "prompt-profile: invalid %q (want standard or compact)\n", *promptProfileFlag)
		os.Exit(4)
	}

	// An explicitly empty path is a usage error, not an omitted policy.
	// Validation performs no I/O, including when --version is requested.
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "rate-card" && *rateCardFile == "" {
			fmt.Fprintln(os.Stderr, "rate-card: explicit path must not be empty")
			os.Exit(4)
		}
	})

	if *versionFlag {
		fmt.Fprintln(os.Stdout, version.String())
		return
	}

	// Resolve the task prompt up front so usage errors exit 4 before any
	// service is wired. headless permits an empty prompt (the runner decides).
	var prompt string
	if *headlessFlag || *promptText != "" {
		p, perr := cli.ResolvePrompt(*promptFile, *promptText)
		if perr != nil {
			fmt.Fprintln(os.Stderr, "prompt:", perr)
			os.Exit(4)
		}
		prompt = p
	}

	// Hand off to the zapp lifecycle harness: tui.Launch.Create wires the
	// services (registering closers), tui.Launch.Run drives the
	// TUI/headless task.
	os.Exit(zapp.New(tui.Launch{
		EnvFile:       *envFile,
		AgentName:     *agentName,
		Resume:        *resumeFlag,
		Headless:      *headlessFlag,
		Prompt:        prompt,
		PromptProfile: promptProfile,
		Protocol:      protocol,
		RateCardFile:  *rateCardFile,
		ReportFile:    *reportFile,
		MaxIter:       *maxIterFlag,
		PprofAddr:     *pprofAddr,
		TraceFile:     *traceFile,
	}, zapp.WithPanicHandler[*tui.Zarlcode](recordPanic)).Run(context.Background()))
}

func recordPanic(appName string, recovered any) {
	stack := debug.Stack()
	now := time.Now()
	body := fmt.Sprintf("%s panic recovered at %s\n\npanic: %v\n\n%s", appName, now.Format(time.RFC3339Nano), recovered, stack)

	path := ""
	if cacheDir, err := home.CacheDir(); err == nil {
		logDir := filepath.Join(cacheDir, "logs")
		if err := os.MkdirAll(logDir, 0o700); err == nil {
			path = filepath.Join(logDir, fmt.Sprintf("%s_crash_%s.log", appName, now.Format("2006-01-02_15-04-05")))
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				path = ""
			}
		}
	}

	if path != "" {
		fmt.Fprintf(os.Stderr, "%s: panic recovered; crash log written to %s\n", appName, path)
		return
	}
	fmt.Fprintln(os.Stderr, body)
}
