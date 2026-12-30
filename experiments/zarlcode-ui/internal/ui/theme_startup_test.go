package ui_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
)

func TestStartupTheme(t *testing.T) {
	const child = "ZARLCODE_TEST_THEME_CHILD"
	const themePath = "zarlcode-desktop/theme.json"

	type colors struct {
		background, text, card, accent, primary, muted, border, danger, ring uint32
		dark                                                                 bool
	}
	carbon := colors{0x101315, 0xeae4d3, 0x171e21, 0x39484e, 0xacc7d0, 0xb9cfd0, 0x565f62, 0xf5a997, 0xff583a, true}
	light := colors{0xf9fafb, 0x192329, 0xffffff, 0xcbdde8, 0x154e76, 0x425661, 0x708390, 0x952d26, 0xa51f12, false}
	highContrast := colors{0, 0xffffff, 0x101010, 0x363636, 0x8fefff, 0xe4e4e4, 0xa6a6a6, 0xffb4ad, 0xfff000, true}

	for _, tt := range []struct {
		name, preset, config string
		fixture              string
		want                 colors
		wantMark             bool
		wantErr              error
	}{
		{name: "implicit_carbon_locks_on_view", want: carbon, wantMark: true},
		{name: "carbon", preset: ui.DefaultThemePreset, want: carbon, wantMark: true},
		{name: "light", preset: "light", want: light},
		{name: "high_contrast", preset: "high-contrast", config: `{}`, want: highContrast},
		{name: "user_overrides", preset: "light", config: `{
			"background":"#FAFAFA", "text":"#112233", "surface":"#F0F0F0", "selection":"#DDDDDD",
			"primary":"#455667", "muted":"#465768", "border":"#68798A", "danger":"#912815", "focus":"#096332",
			"subtle":"#eeeeee", "accent":"#364758", "success":"#215432", "warning":"#614210"
		}`, want: colors{0xfafafa, 0x112233, 0xf0f0f0, 0xdddddd, 0x455667, 0x465768, 0x68798a, 0x912815, 0x096332, false}},
		{name: "carbon_plain", preset: "carbon", config: `{"headerMark":"none"}`, want: carbon},
		{name: "light_slashes", preset: "light", config: `{"headerMark":"slashes"}`, want: light, wantMark: true},
		{name: "invalid_header_mark", preset: "light", config: `{"headerMark":"invalid"}`, want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "workspace_ignored", preset: "light", fixture: "workspace", want: light},
		{name: "unknown_preset", preset: "not-a-theme", want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "unknown_key", preset: "light", config: `{"background":"#ffffff","command":"#001122"}`, want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "duplicate_key", preset: "light", config: `{"text":"#111111","te\u0078t":"#222222"}`, want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "bad_hex", preset: "light", config: `{"text":"#zzzzzz"}`, want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "alpha_rejected", preset: "light", config: `{"text":"#11223344"}`, want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "non_string", preset: "light", config: `{"text":{"color":"#112233"}}`, want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "null_value", preset: "light", config: `{"text":null}`, want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "null_file", preset: "light", config: `null`, want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "trailing_data", preset: "light", config: `{} {}`, want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "too_large", preset: "light", config: `{}` + strings.Repeat(" ", 16<<10), want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "theme_is_directory", preset: "light", fixture: "directory", want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "theme_is_symlink", preset: "light", fixture: "file_link", want: carbon, wantErr: ui.ErrInvalidTheme},
		{name: "desktop_config_is_symlink", preset: "light", fixture: "dir_link", want: carbon, wantErr: ui.ErrInvalidTheme},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Each invocation is a distinct app startup; no global reset for tests.
			if os.Getenv(child) != "1" {
				home, workspace := t.TempDir(), t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("XDG_CONFIG_HOME", home)
				t.Setenv("AppData", home)
				configDir, err := os.UserConfigDir()
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(configDir, themePath)
				if tt.config != "" {
					writeThemeFixture(t, path, tt.config)
				}
				switch tt.fixture {
				case "workspace":
					writeThemeFixture(t, filepath.Join(workspace, "theme.json"), `invalid theme`)
					writeThemeFixture(t, filepath.Join(workspace, themePath), `invalid theme`)
				case "directory":
					if err := os.MkdirAll(path, 0o700); err != nil {
						t.Fatal(err)
					}
				case "file_link", "dir_link":
					target := filepath.Join(workspace, themePath)
					writeThemeFixture(t, target, `{}`)
					if tt.fixture == "dir_link" {
						path, target = filepath.Dir(path), filepath.Dir(target)
					}
					if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, path); err != nil {
						t.Skipf("create symlink fixture: %v", err)
					}
				}
				t.Setenv(child, "1")
				t.Setenv("GORACE", "atexit_sleep_ms=0")
				exe, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestStartupTheme$/^"+tt.name+"$", "-test.timeout=30s")
				cmd.Dir = workspace
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("isolated startup: %v\n%s", err, output)
				}
				return
			}

			if tt.preset != "" {
				if err := ui.ConfigureStartupTheme(tt.preset); !errors.Is(err, tt.wantErr) {
					t.Fatalf("configure %q: %v; want %v", tt.preset, err, tt.wantErr)
				}
				if tt.wantErr == nil {
					if err := ui.ConfigureStartupTheme("high-contrast"); !errors.Is(err, ui.ErrThemeLocked) {
						t.Fatalf("second startup selection: %v; want %v", err, ui.ErrThemeLocked)
					}
				}
			}
			view, err := ui.NewView(0, 1, false, "", time.Now)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(view.UI.Close)
			want := tt.want
			got := view.Theme
			if got.Background != f.RGB(want.background) || got.Foreground != f.RGB(want.text) ||
				got.Card != f.RGB(want.card) || got.Accent != f.RGB(want.accent) || got.Primary != f.RGB(want.primary) ||
				got.MutedForeground != f.RGB(want.muted) || got.Border != f.RGB(want.border) ||
				got.Destructive != f.RGB(want.danger) || got.Ring != f.RGB(want.ring) || got.Dark != want.dark {
				t.Fatalf("unexpected palette: %+v; expected %+v", got, want)
			}
			if err := ui.ConfigureStartupTheme("high-contrast"); !errors.Is(err, ui.ErrThemeLocked) {
				t.Fatalf("change after building view: %v; want %v", err, ui.ErrThemeLocked)
			}
			live, err := ui.NewSessions(session.Launch{Root: t.TempDir()}, session.Luna, "")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(live.UI.Close)
			t.Cleanup(live.Close)
			if live.Theme != got {
				t.Fatal("live session and replay view did not share the startup theme")
			}
			wantMark := tt.wantMark || tt.wantErr != nil // rejected overrides leave Carbon defaults intact
			for _, bar := range []string{"welcome-header", "session-header", "settings-header"} {
				if _, present := live.UI.Lookup(bar + "-mark"); present != wantMark {
					t.Errorf("%s mark present = %t, want %t", bar, present, wantMark)
				}
			}
			switch tt.name {
			case "light", "high_contrast", "carbon":
				checkWorkbenchAppearance(t, tt.name)
			}
		})
	}
}

func writeThemeFixture(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
