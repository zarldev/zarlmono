package ui_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
	"github.com/zarldev/zarlmono/zkit/tui/theme"
)

func TestSharedDefaultPalette(t *testing.T) {
	if _, ok := theme.ByName("ansi-bbs"); !ok {
		t.Fatal("shared ansi-bbs palette missing")
	}
	implicit := newDriver(t, &driverService{}, ui.Options{})
	explicit := newDriver(t, &driverService{}, ui.Options{Theme: "ansi-bbs"})
	if implicit.model.View().Content != explicit.model.View().Content {
		t.Fatal("default rendering does not use the shared ansi-bbs palette")
	}
}
