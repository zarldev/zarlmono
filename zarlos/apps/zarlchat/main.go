package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/appearance"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
	"github.com/zarldev/zarlmono/zkit/zapp"
)

const (
	version      = "0.1.0-dev"
	sessionScope = "session"
)

type options struct {
	demo, noImages, snapshot, version                       bool
	disconnected, ascii, listThemes, themeInfo              bool
	dataDir, themeName, themeScope, themeInherit, workspace string
}
type program struct{ options options }
type instance struct{ backend chat.Backend }

func (program) Name() string { return "zarlchat" }
func (p program) Create(ctx context.Context, lifecycle *zapp.App[*instance]) (*instance, error) {
	if p.options.version {
		return &instance{}, nil
	}
	if p.options.snapshot && !p.options.demo {
		return nil, errors.New("--snapshot requires --demo; real conversations are never dumped")
	}
	if p.options.listThemes {
		return &instance{}, nil
	}
	if p.options.themeName != "" {
		if _, ok := theme.ByName(p.options.themeName); !ok {
			return nil, fmt.Errorf("unknown theme %q; see --list-themes", p.options.themeName)
		}
	}
	if p.options.themeInfo || p.options.themeInherit != "" || p.options.themeScope != sessionScope {
		return &instance{}, nil
	}
	var backend chat.Backend
	if p.options.demo {
		backend = chat.NewDemo()
	} else {
		dir := p.options.dataDir
		if dir == "" {
			base := os.Getenv("XDG_DATA_HOME")
			if base == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return nil, err
				}
				base = filepath.Join(home, ".local", "share")
			}
			dir = filepath.Join(base, "zarlchat")
		}
		absolute, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		backend = whatsapp.New(ctx, absolute)
	}
	if err := lifecycle.AddCloser("messaging", backend); err != nil {
		return nil, errors.Join(err, backend.Close())
	}
	return &instance{backend}, nil
}
func (p program) Run(ctx context.Context, _ *zapp.App[*instance], state *instance) int {
	if p.options.version {
		fmt.Fprintln(os.Stdout, "zarlchat", version)
		return 0
	}
	if p.options.listThemes {
		for _, palette := range theme.Builtins() {
			fmt.Fprintln(os.Stdout, palette.Name)
		}
		return 0
	}
	workspace, err := appearance.CanonicalWorkspace(p.options.workspace)
	if err != nil {
		fmt.Fprintln(os.Stderr, "chat: workspace:", err)
		return 1
	}
	path, err := appearance.DefaultPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "chat: appearance:", err)
		return 1
	}
	store := appearance.New(path)
	if p.options.themeScope != sessionScope && p.options.themeName != "" {
		target, e := appearance.TargetFor(p.options.themeScope, "zarlchat", workspace)
		if e != nil {
			fmt.Fprintln(os.Stderr, "chat:", e)
			return 1
		}
		if e = store.Set(ctx, target, p.options.themeName); e != nil {
			fmt.Fprintln(os.Stderr, "chat:", e)
			return 1
		}
	}
	if p.options.themeInherit != "" {
		target, e := appearance.TargetFor(p.options.themeInherit, "zarlchat", workspace)
		if e != nil {
			fmt.Fprintln(os.Stderr, "chat:", e)
			return 1
		}
		if e = store.Reset(ctx, target); e != nil {
			fmt.Fprintln(os.Stderr, "chat:", e)
			return 1
		}
	}
	if p.options.themeInfo || p.options.themeScope != sessionScope || p.options.themeInherit != "" {
		session := ""
		if p.options.themeScope == sessionScope {
			session = p.options.themeName
		}
		lines, diagnostic := store.Describe(ctx, "zarlchat", workspace, session)
		for _, line := range lines {
			fmt.Fprintln(os.Stdout, line)
		}
		if diagnostic != nil {
			fmt.Fprintln(os.Stderr, "chat: appearance:", diagnostic)
			return 1
		}
		return 0
	}
	opts := ui.Options{Demo: p.options.demo, NoImages: p.options.noImages, AutoConnect: !p.options.disconnected && !p.options.demo, Theme: p.options.themeName, ASCII: p.options.ascii, Appearance: store, Workspace: workspace}
	if p.options.snapshot {
		fmt.Fprintln(os.Stdout, ui.New(ctx, state.backend, opts).View().Content)
		return 0
	}
	if err := ui.Run(ctx, state.backend, opts); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "chat:", err)
		return 1
	}
	return 0
}
func main() {
	// Apply only to this process, before any runtime work creates session sidecars.
	unix.Umask(0077)
	var opts options
	flag.BoolVar(&opts.demo, "demo", false, "offline fixture: no account, files or network")
	flag.BoolVar(&opts.noImages, "no-native-images", false, "use portable half-block previews instead of Kitty/Ghostty graphics")
	flag.BoolVar(&opts.snapshot, "snapshot", false, "print a fixed-size offline demo view and exit (requires --demo)")
	flag.BoolVar(&opts.version, "version", false, "print version and exit")
	flag.BoolVar(&opts.disconnected, "disconnected", false, "do not automatically resume the saved WhatsApp session")
	flag.StringVar(&opts.dataDir, "data-dir", "", "private WhatsApp profile directory")
	flag.StringVar(&opts.themeName, "theme", "", "session palette (or save with --theme-scope)")
	flag.StringVar(&opts.themeScope, "theme-scope", sessionScope, "theme save scope: session|global|app|workspace")
	flag.StringVar(&opts.themeInherit, "theme-inherit", "", "reset an override: global|app|workspace")
	flag.BoolVar(&opts.themeInfo, "theme-info", false, "show effective palette and explicit overrides without account startup")
	flag.StringVar(&opts.workspace, "workspace", "", "absolute workspace identity for appearance (default: current directory)")
	flag.BoolVar(&opts.listThemes, "list-themes", false, "list available catalogue themes and exit")
	flag.BoolVar(&opts.ascii, "ascii", false, "ASCII for new chrome only (not images or message content)")
	flag.Parse()
	if opts.themeScope != sessionScope && opts.themeName == "" {
		fmt.Fprintln(os.Stderr, "--theme-scope requires --theme")
		os.Exit(2)
	}
	if opts.themeInherit != "" && (opts.themeScope != sessionScope || opts.themeName != "") {
		fmt.Fprintln(os.Stderr, "--theme-inherit cannot be combined with --theme or --theme-scope")
		os.Exit(2)
	}
	if opts.themeScope != sessionScope && opts.themeScope != "global" && opts.themeScope != "app" && opts.themeScope != "workspace" {
		fmt.Fprintln(os.Stderr, "invalid --theme-scope")
		os.Exit(2)
	}
	if opts.themeInherit != "" && opts.themeInherit != "global" && opts.themeInherit != "app" && opts.themeInherit != "workspace" {
		fmt.Fprintln(os.Stderr, "invalid --theme-inherit")
		os.Exit(2)
	}
	app := zapp.New[*instance](program{opts}, zapp.WithShutdownTimeout[*instance](10*time.Second))
	os.Exit(app.Run(context.Background()))
}
