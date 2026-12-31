//go:build linux && cgo && ghostty

package ui_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
	"github.com/zarldev/zarlmono/zkit/db"
)

// This opt-in test opens and closes its own GTK window. Only the embedded
// browser can issue the JS callback. No credentials or provider are used.
func TestNativeLocalPreview(t *testing.T) {
	if os.Getenv("ZARLCODE_NATIVE_PREVIEW_TEST") != "1" {
		t.Skip("requires a native desktop")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	cmd.Env = append(os.Environ(), "ZARLCODE_PREVIEW_FIXTURE="+t.TempDir())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native fixture: %v\n%s", err, output)
	}
}

// Wails needs the initial OS thread, not a testing.T worker.
func nativePreview(root string) error {
	var rendered, updated, escaped atomic.Bool
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { escaped.Store(true) }))
	defer outside.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ready":
			rendered.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case "/updated":
			updated.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Cache-Control", "no-store")
			if rendered.Load() {
				fmt.Fprintf(w, `<h1>updated</h1><script>fetch('/updated').then(()=>location.href='%s')</script>`, outside.URL)
			} else {
				fmt.Fprint(w, `<h1>preview</h1><script>if (!window.wails && !window.runtime && !window._wails) fetch('/ready')</script>`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer local.Close()
	store, err := db.Open(context.Background(), filepath.Join(root, "state.db"))
	if err != nil {
		return err
	}
	defer store.Close()
	app := application.New(application.Options{Name: "zarlcode preview fixture"})
	content := window.Retained(func() (*window.View, error) {
		v, err := ui.NewSessions(session.Launch{Root: root, Store: store}, "preview fixture", "")
		if err != nil {
			return nil, err
		}
		u := v.UI
		update := v.Update
		clip := new(testClipboard)
		deadline := time.Now().Add(9 * time.Second)
		step := -10
		click := func(id string) bool {
			b, ok := u.Bounds(id)
			if !ok || b.W < 5 || !u.Visible(id) {
				return false
			}
			u.PointerDown(b.X+5, b.Y+5)
			u.PointerUp(b.X+5, b.Y+5)
			return true
		}
		v.NextUpdate = func() time.Duration { return 30 * time.Millisecond }
		v.Update = func() bool {
			changed := update()
			if time.Now().After(deadline) {
				app.Quit()
				return false
			}
			switch step {
			case -10:
				if click("start-settings") {
					step++
				}
			case -9:
				if u.Visible("use-openai-codex") && click("category-1") {
					step++
				}
			case -8:
				if u.Visible("setting-model") && click("settings-back") {
					step++
				}
			case -7:
				if click("skip") {
					step++
				}
			case -6:
				if !u.Visible("terminal") {
					click("inspector-tools")
					break
				}
				if click("terminal") {
					step++
				}
			case -5:
				if u.Focused() == "terminal-screen" {
					u.TextInput("printf native > terminal-smoke")
					u.KeyDown(f.KeyEnter, false)
					u.KeyUp(f.KeyEnter, false)
					step++
				}
			case -4:
				if data, err := os.ReadFile(filepath.Join(root, "terminal-smoke")); err == nil && string(data) == "native" {
					step++
				}
			case -3:
				if click("inspect-plan") {
					step++
				}
			case -2:
				if b, ok := u.Bounds("inspect-body"); ok && b.W > 40 && u.Visible("inspect-body") {
					u.Clipboard = clip // never modify the user's clipboard
					u.PointerDown(b.X+7, b.Y+10)
					u.PointerMove(b.X+260, b.Y+10)
					u.PointerUp(b.X+260, b.Y+10)
					step++
				}
			case -1:
				if click("copy-selection") && clip.text == "no plan published yet." {
					step++
				}
			case 0:
				if click("inspect-preview") {
					step++
				}
			case 1:
				if click("preview-url") {
					u.TextInput(local.URL)
					step++
				}
			case 2:
				if click("preview-go") {
					step++
				}
			case 3:
				if rendered.Load() && click("preview-reload") {
					step++
				}
			case 4:
				if updated.Load() {
					deadline = time.Now().Add(600 * time.Millisecond)
					step++
				}
			default:
				return changed
			}
			return true
		}
		return v, nil
	})
	app.Window.NewFluidUIWindow(application.FluidUIWindowOptions{Title: "zarlcode · preview test", Width: 1280, Height: 830, Content: content})
	if err := app.Run(); err != nil {
		return err
	}
	if !rendered.Load() || !updated.Load() || escaped.Load() {
		return fmt.Errorf("local JS executed=%t, fresh page=%t, foreign navigation reached=%t", rendered.Load(), updated.Load(), escaped.Load())
	}
	return nil
}
