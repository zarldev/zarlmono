package ui

import (
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"image/color"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

const (
	desktopThemeDir = "zarlcode-desktop"
	themeFile       = "theme.json"
	maxThemeBytes   = 16 << 10
)

func applyUserTheme(p *desktopPalette) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return fmt.Errorf("locate user theme: %w", err)
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("%w: user config directory must be absolute", ErrInvalidTheme)
	}
	data, err := readUserTheme(dir)
	if err != nil {
		return fmt.Errorf("load %s: %w", filepath.Join(dir, desktopThemeDir, themeFile), err)
	}
	if data == nil {
		return nil // No user override file.
	}

	var overrides map[string]string
	if err := json.Unmarshal(data, &overrides); err != nil {
		return fmt.Errorf("%w: parse %s: %w", ErrInvalidTheme, themeFile, err)
	}
	if overrides == nil {
		return fmt.Errorf("%w: %s must contain an object of theme overrides", ErrInvalidTheme, themeFile)
	}
	for _, role := range slices.Sorted(maps.Keys(overrides)) {
		if err := p.override(role, overrides[role]); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrInvalidTheme, themeFile, err)
		}
	}
	return nil
}

func readUserTheme(dir string) ([]byte, error) {
	userRoot, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open user config directory: %w", err)
	}
	defer userRoot.Close()

	desktopInfo, err := userRoot.Lstat(desktopThemeDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect desktop config directory: %w", err)
	}
	if !desktopInfo.IsDir() {
		return nil, fmt.Errorf("%w: desktop config must be a directory, not a link or file", ErrInvalidTheme)
	}
	desktop, err := userRoot.OpenRoot(desktopThemeDir)
	if err != nil {
		return nil, fmt.Errorf("open desktop config directory: %w", err)
	}
	defer desktop.Close()
	openedDir, err := desktop.Stat(".")
	if err != nil {
		return nil, fmt.Errorf("stat desktop config directory: %w", err)
	}
	if !os.SameFile(desktopInfo, openedDir) {
		return nil, fmt.Errorf("%w: desktop config directory changed while opening", ErrInvalidTheme)
	}

	info, err := desktop.Lstat(themeFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("inspect theme file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: theme file must be a regular file, not a link", ErrInvalidTheme)
	}
	file, err := desktop.Open(themeFile)
	if err != nil {
		return nil, fmt.Errorf("open theme file: %w", err)
	}
	defer file.Close()
	openedFile, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat theme file: %w", err)
	}
	if !openedFile.Mode().IsRegular() || !os.SameFile(info, openedFile) {
		return nil, fmt.Errorf("%w: theme file changed while opening", ErrInvalidTheme)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxThemeBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read theme file: %w", err)
	}
	if len(data) > maxThemeBytes {
		return nil, fmt.Errorf("%w: theme file exceeds %d bytes", ErrInvalidTheme, maxThemeBytes)
	}
	return data, nil
}

func (p *desktopPalette) override(role, value string) error {
	if role == "headerMark" {
		switch value {
		case "slashes", "none":
			p.headerSlashes = value == "slashes"
			return nil
		default:
			return errors.New("headerMark must be slashes or none")
		}
	}
	var channels [3]byte
	if len(value) != 7 || value[0] != '#' {
		return fmt.Errorf("color %q must be #RRGGBB", role)
	}
	if _, err := hex.Decode(channels[:], []byte(value[1:])); err != nil {
		return fmt.Errorf("color %q must be #RRGGBB", role)
	}
	c := color.NRGBA{R: channels[0], G: channels[1], B: channels[2], A: 255}
	switch role {
	case "background":
		p.background = c
	case "surface":
		p.surface = c
	case "subtle":
		p.subtle = c
	case "selection":
		p.selection = c
	case "text":
		p.text = c
	case "muted":
		p.muted = c
	case "primary":
		p.primary = c
	case "accent":
		p.accent = c
	case "success":
		p.success = c
	case "warning":
		p.warning = c
	case "danger":
		p.danger = c
	case "border":
		p.border = c
	case "focus":
		p.focus = c
	default:
		return fmt.Errorf("unknown color role %q", role)
	}
	return nil
}
