package ui_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

type menuConnectFake struct {
	driverService
	passes []string
}

func (f *menuConnectFake) Connect(_ context.Context, pass string, _ func(music.AuthCode)) error {
	f.passes = append(f.passes, pass)
	return nil
}

func TestMenuVaultConnectConfirmationAndReturn(t *testing.T) {
	f := &menuConnectFake{}
	d := menuSessionDriver(t, f, ui.Options{})
	d.key("f")
	d.has("░░░")
	d.key("m")
	d.key("enter")
	d.has("connect · vault passphrase")
	if len(f.passes) != 0 {
		t.Fatal("menu connect must not connect before confirmation")
	}
	d.key("fixture")
	d.key("enter")
	d.has("connect · confirm passphrase")
	if len(f.passes) != 0 {
		t.Fatal("first passphrase submission connected")
	}
	d.key("different")
	d.key("enter")
	d.has("connect · vault passphrase")
	if len(f.passes) != 0 {
		t.Fatal("mismatched passphrase connected")
	}
	d.key("fixture")
	d.key("enter")
	d.key("fixture")
	cmd := d.send(keyPress("enter"))
	d.has("connect · authorization")
	if cmd == nil {
		t.Fatal("matching confirmation did not schedule connection")
	}
	d.send(cmd())
	if len(f.passes) != 1 || f.passes[0] != "fixture" || !strings.Contains(d.view(), "settings / actions") {
		t.Fatalf("connection completion: passes=%v view=%s", f.passes, d.view())
	}
	d.key("esc")
	if strings.Contains(d.view(), "settings / actions") || !strings.Contains(d.view(), "░░░") {
		t.Fatal("menu did not close")
	}
	selectMenu(t, d, 0)
	d.key("discard me")
	d.key("esc")
	if !strings.Contains(d.view(), "settings / actions") || strings.Contains(d.view(), "discard me") || len(f.passes) != 1 {
		t.Fatal("vault cancellation did not clear input and return to menu")
	}
}

func TestMenuDetailsMatchLibraryRequestFooter(t *testing.T) {
	f := &menuStatusService{status: music.RequestStatus{HTTPStatus: 429, Operation: "saved artists"}}
	d := menuSessionDriver(t, f, ui.Options{})
	d.has("429")
	selectMenu(t, d, 9)
	d.has("429")
	d.key("enter")
	d.has("settings / actions")
}

func TestMenuCannotActivateInvisibleEntry(t *testing.T) {
	d := menuSessionDriver(t, &driverService{}, ui.Options{})
	d.resize(8, 4)
	d.key("m")
	cmd := d.send(keyPress("enter"))
	d.resize(90, 35)
	if cmd != nil || !strings.Contains(d.view(), "settings / actions") {
		t.Fatal("Enter activated an invisible menu item")
	}
}
