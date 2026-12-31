package ui

import (
	"errors"
	"fmt"
	"image/color"
	"sync"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

// DefaultThemePreset preserves the original Carbon Copy colors.
const DefaultThemePreset = "carbon"

// ErrInvalidTheme identifies an unknown preset or invalid user theme file.
var ErrInvalidTheme = errors.New("invalid desktop theme")

// ErrThemeLocked means the startup palette was already selected or used by a view.
var ErrThemeLocked = errors.New("startup theme is already locked")

type desktopPalette struct {
	background, surface, subtle, selection  color.NRGBA
	text, muted, primary, accent            color.NRGBA
	success, warning, danger, border, focus color.NRGBA
	light, headerSlashes                    bool
}

var startupTheme struct {
	mu     sync.Mutex
	locked bool
	light  bool
}

// ConfigureStartupTheme selects carbon, light, or high-contrast and applies
// optional appearance overrides from zarlcode-desktop/theme.json under the OS user
// config directory. Call once at app startup, before constructing any views.
// A successful call or the first view's theme selection locks the palette.
// Invalid configuration leaves the palette unchanged.
func ConfigureStartupTheme(preset string) error {
	startupTheme.mu.Lock()
	defer startupTheme.mu.Unlock()
	if startupTheme.locked {
		return ErrThemeLocked
	}

	p, err := presetPalette(preset)
	if err != nil {
		return err
	}
	if err := applyUserTheme(&p); err != nil {
		return err
	}

	carbon, raised, graphite, selection = p.background, p.surface, p.subtle, p.selection
	ink, muted, steel, mauve = p.text, p.muted, p.primary, p.accent
	sage, amber, salmon, guide, focus = p.success, p.warning, p.danger, p.border, p.focus
	headerSlashes = p.headerSlashes
	startupTheme.light = p.light
	startupTheme.locked = true
	return nil
}

func sealStartupTheme() (light bool) {
	startupTheme.mu.Lock()
	defer startupTheme.mu.Unlock()
	startupTheme.locked = true
	return startupTheme.light
}

func carbonPalette() desktopPalette {
	return desktopPalette{
		headerSlashes: true,
		background:    f.RGB(0x101315), surface: f.RGB(0x171e21), subtle: f.RGB(0x252b2e), selection: f.RGB(0x39484e),
		text: f.RGB(0xeae4d3), muted: f.RGB(0xb9cfd0), primary: f.RGB(0xacc7d0), accent: f.RGB(0xd3c2d7),
		success: f.RGB(0xa5bdab), warning: f.RGB(0xd8b682), danger: f.RGB(0xf5a997), border: f.RGB(0x565f62), focus: f.RGB(0xff583a),
	}
}

func presetPalette(preset string) (desktopPalette, error) {
	switch preset {
	case DefaultThemePreset:
		return carbonPalette(), nil
	case "light":
		return desktopPalette{
			background: f.RGB(0xf9fafb), surface: f.RGB(0xffffff), subtle: f.RGB(0xeaf0f3), selection: f.RGB(0xcbdde8),
			text: f.RGB(0x192329), muted: f.RGB(0x425661), primary: f.RGB(0x154e76), accent: f.RGB(0x674078),
			success: f.RGB(0x245536), warning: f.RGB(0x704606), danger: f.RGB(0x952d26), border: f.RGB(0x708390), focus: f.RGB(0xa51f12),
			light: true,
		}, nil
	case "high-contrast":
		return desktopPalette{
			background: f.RGB(0x000000), surface: f.RGB(0x101010), subtle: f.RGB(0x202020), selection: f.RGB(0x363636),
			text: f.RGB(0xffffff), muted: f.RGB(0xe4e4e4), primary: f.RGB(0x8fefff), accent: f.RGB(0xf7c8ff),
			success: f.RGB(0xa5ffab), warning: f.RGB(0xffe279), danger: f.RGB(0xffb4ad), border: f.RGB(0xa6a6a6), focus: f.RGB(0xfff000),
		}, nil
	default:
		return desktopPalette{}, fmt.Errorf("%w: unknown -theme %q (choose carbon, light, or high-contrast)", ErrInvalidTheme, preset)
	}
}
