// Package cli owns zarlplayer's command-line configuration and application lifecycle.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/app"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/appearance"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
	"github.com/zarldev/zarlmono/zkit/zapp"
)

const version = "0.1.0-dev"
const playerName = "zarlplayer"
const sessionScope = "session"

type options struct {
	demo                bool
	dataDir             string
	version             bool
	theme               string
	listThemes          bool
	themeScope          string
	themeInherit        string
	themeInfo           bool
	workspace           string
	ascii               bool
	reauthorize         bool
	noMPRIS             bool
	libraryClientID     string
	libraryRedirectURI  string
	artworkCacheMiB     int
	artworkCacheEntries int
}
type instance struct {
	runtime *app.Runtime
	options options
}
type program struct{ options options }

func (program) Name() string { return playerName }
func (p program) Create(ctx context.Context, lifecycle *zapp.App[*instance]) (*instance, error) {
	if p.options.version {
		return &instance{options: p.options}, nil
	}
	if err := p.options.validateAppearance(); err != nil {
		return nil, err
	}
	if p.options.theme != "" {
		if _, ok := theme.ByName(p.options.theme); !ok {
			return nil, fmt.Errorf("unknown theme %q (use --list-themes)", p.options.theme)
		}
	}
	if p.options.artworkCacheMiB < 0 || p.options.artworkCacheMiB > 8192 {
		return nil, errors.New("artwork cache size must be 0 (default) or 16..8192 MiB")
	}
	if _, err := music.ValidateArtworkPolicy(music.ArtworkPolicy{MaxBytes: int64(p.options.artworkCacheMiB) << 20, MaxEntries: p.options.artworkCacheEntries}); err != nil {
		return nil, err
	}
	if p.options.appearanceOnly() {
		return &instance{options: p.options}, nil
	}
	runtime, err := app.Build(ctx, app.Config{Demo: p.options.demo, DataDir: p.options.dataDir, Reauthorize: p.options.reauthorize, NoMPRIS: p.options.noMPRIS, LibraryClientID: p.options.libraryClientID, LibraryRedirectURI: p.options.libraryRedirectURI, Artwork: music.ArtworkPolicy{MaxBytes: int64(p.options.artworkCacheMiB) << 20, MaxEntries: p.options.artworkCacheEntries}})
	if err != nil {
		return nil, err
	}
	if err := lifecycle.AddCloser("runtime", runtime); err != nil {
		return nil, errors.Join(err, runtime.Close())
	}
	for _, warning := range runtime.Warnings {
		fmt.Fprintln(os.Stderr, warning)
	}
	return &instance{runtime: runtime, options: p.options}, nil
}
func (program) Run(ctx context.Context, _ *zapp.App[*instance], state *instance) int {
	if state.options.version {
		fmt.Fprintf(os.Stdout, "%s %s\n", playerName, version)
		return 0
	}
	if state.options.appearanceOnly() {
		if err := state.options.appearanceCommand(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if err := ui.Run(ctx, state.runtime.Service, ui.Options{Demo: state.options.demo, DataDir: state.runtime.DataDir, Theme: state.options.theme, Workspace: state.options.workspacePath(), ASCII: state.options.ascii, AutoUnlock: !state.options.demo && !state.options.reauthorize, ArtworkCacheMiB: state.options.artworkCacheMiB, ArtworkCacheEntries: state.options.artworkCacheEntries}); err != nil {
		fmt.Fprintln(os.Stderr, "player:", err)
		return 1
	}
	return 0
}

// Run parses a fresh command line and runs the player, closing opened resources before returning.
func Run(ctx context.Context, args []string) int {
	var opts options
	flags := flag.NewFlagSet(playerName, flag.ContinueOnError)
	flags.BoolVar(&opts.demo, "demo", false, "offline UI fixture mode (no Spotify, no audio, no credentials)")
	flags.StringVar(&opts.dataDir, "data-dir", "", "isolated player data directory")
	flags.StringVar(&opts.theme, "theme", "", "shared theme name (default ansi-bbs)")
	flags.StringVar(&opts.themeScope, "theme-scope", "", "save --theme at session, global, app or workspace scope")
	flags.StringVar(&opts.themeInherit, "theme-inherit", "", "remove global, app or workspace override")
	flags.BoolVar(&opts.themeInfo, "theme-info", false, "show effective theme and source")
	flags.StringVar(&opts.workspace, "workspace", "", "workspace directory for appearance scope (default current directory)")
	flags.BoolVar(&opts.listThemes, "list-themes", false, "list shared theme names and exit")
	flags.BoolVar(&opts.ascii, "ascii", false, "use ascii for new decorative chrome")
	flags.BoolVar(&opts.reauthorize, "reauthorize", false, "request a fresh playback grant when you choose Connect playback from the m menu; old credentials remain until success")
	flags.BoolVar(&opts.noMPRIS, "no-mpris", false, "disable desktop media controls (for isolated/offline runs)")
	flags.StringVar(&opts.libraryClientID, "library-client-id", "", "Spotify library OAuth client ID")
	flags.StringVar(&opts.libraryRedirectURI, "library-redirect-uri", "", "registered loopback library OAuth redirect URI")
	flags.IntVar(&opts.artworkCacheMiB, "artwork-cache-mib", 0, "artwork disk cache MiB (default 1024; range 16..8192)")
	flags.IntVar(&opts.artworkCacheEntries, "artwork-cache-entries", 0, "artwork disk cache entry budget (default 8192; range 1..65536)")
	flags.BoolVar(&opts.version, "version", false, "print version and exit")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if opts.listThemes {
		for _, palette := range theme.Builtins() {
			fmt.Fprintln(os.Stdout, palette.Name)
		}
		return 0
	}
	application := zapp.New[*instance](program{opts}, zapp.WithShutdownTimeout[*instance](5*time.Second))
	return application.Run(ctx)
}

func (o options) workspacePath() string {
	path := o.workspace
	if canonical, err := appearance.CanonicalWorkspace(path); err == nil {
		return canonical
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
func (o options) appearanceOnly() bool {
	return o.themeInfo || (o.themeScope != "" && o.themeScope != sessionScope) || o.themeInherit != ""
}
func (o options) validateAppearance() error {
	if o.themeScope != "" {
		if o.theme == "" {
			return errors.New("--theme-scope requires --theme")
		}
		switch o.themeScope {
		case sessionScope, "global", "app", "workspace":
		default:
			return errors.New("invalid --theme-scope")
		}
	}
	if o.themeInherit != "" {
		if o.themeScope != "" || o.theme != "" {
			return errors.New("--theme-inherit cannot be combined with --theme or --theme-scope")
		}
		switch o.themeInherit {
		case "global", "app", "workspace":
		default:
			return errors.New("invalid --theme-inherit")
		}
	}
	return nil
}
func (o options) appearanceCommand(ctx context.Context) error {
	if o.themeScope != "" && o.themeInherit != "" {
		return errors.New("--theme-scope and --theme-inherit cannot be combined")
	}
	path, err := appearance.DefaultPath()
	if err != nil {
		return err
	}
	store := appearance.New(path)
	if o.themeScope != "" {
		if o.theme == "" {
			return errors.New("--theme-scope requires --theme")
		}
		if o.themeScope != sessionScope {
			target, err := appearance.TargetFor(o.themeScope, playerName, o.workspacePath())
			if err != nil {
				return err
			}
			if err := store.Set(ctx, target, o.theme); err != nil {
				return err
			}
		}
	}
	if o.themeInherit != "" {
		target, err := appearance.TargetFor(o.themeInherit, playerName, o.workspacePath())
		if err != nil {
			return err
		}
		if err := store.Reset(ctx, target); err != nil {
			return err
		}
	}
	session := ""
	if o.themeScope == sessionScope || o.themeScope == "" {
		session = o.theme
	}
	lines, err := store.Describe(ctx, playerName, o.workspacePath(), session)
	for _, line := range lines {
		fmt.Fprintln(os.Stdout, line)
	}
	return err
}
