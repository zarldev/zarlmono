package main

import (
	"flag"
	"log"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
	"github.com/zarldev/zarlmono/zkit/agent/sandbox"
)

func main() {
	sandbox.ExecShim()
	workspace := flag.String("workspace", ".", "project directory for the zarlcode harness")
	replay := flag.Bool("replay", false, "open the isolated tool replay instead of Codex sessions")
	calls := flag.Int("calls", 1000, "tool calls in the simulated turn (1–10000)")
	history := flag.Int("history", 0, "completed tool calls before the turn (0–10000)")
	play := flag.Bool("play", false, "start playback immediately")
	font := flag.String("mono", "", "path to a monospace TTF instead of the built-in font")
	skip := flag.Bool("skip-start", false, "open the workbench without showing recent sessions")
	theme := flag.String("theme", ui.DefaultThemePreset, "startup theme: carbon, light, or high-contrast (optional user overrides in zarlcode-desktop/theme.json)")
	flag.Parse()
	if *calls < 1 || *calls > 10000 || *history < 0 || *history > 10000 {
		log.Fatal("expected -calls 1..10000 and -history 0..10000")
	}
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "play", "history", "calls":
			*replay = true
		}
	})
	if err := ui.ConfigureStartupTheme(*theme); err != nil {
		log.Fatal(err)
	}
	title := "zarlcode / desktop"
	if *replay {
		title = "zarlcode / replay"
	}
	var app *application.App
	var win application.Window
	gate := ui.NewShutdownGate(
		func() { application.InvokeAsync(win.Close) },
		func() { application.InvokeAsync(app.Quit) },
		func() {
			application.InvokeAsync(func() {
				if !win.IsVisible() {
					win.Show()
				}
				if win.IsMinimised() {
					win.UnMinimise()
				}
				win.Focus()
			})
		},
	)
	content := window.Retained(func() (*window.View, error) {
		if *replay {
			return ui.NewView(*history, *calls, *play, *font, time.Now)
		}
		root, err := filepath.Abs(*workspace)
		if err != nil {
			return nil, err
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return nil, err
		}
		return ui.OpenDesktopWithShutdown(session.Launch{Root: root, Prepare: session.PrepareDesktop}, *font, *skip, gate)
	})
	app = application.New(application.Options{
		Name: "zarlcode desktop", ShouldQuit: gate.ShouldQuit,
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	win = app.Window.NewFluidUIWindow(application.FluidUIWindowOptions{
		Title: title, Width: 1280, Height: 830, MinWidth: 640, MinHeight: 540,
		Content: content, EnableFileDrop: !*replay,
	})
	win.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if !gate.ShouldClose() {
			event.Cancel()
		}
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
