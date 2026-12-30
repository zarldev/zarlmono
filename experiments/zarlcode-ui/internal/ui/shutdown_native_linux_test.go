//go:build linux && cgo && !gtk3 && !server

package ui_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
)

const nativeShutdownOptIn = "ZARLCODE_NATIVE_SHUTDOWN_TEST"

// Run with GOWORK=off ZARLCODE_NATIVE_SHUTDOWN_TEST=1 go test -count=1 ./internal/ui -run '^TestNativeShutdownSmoke$'.
// Each case owns its display, buses, settings and app process; none uses the desktop session.
func TestNativeShutdownSmoke(t *testing.T) {
	if os.Getenv(nativeShutdownOptIn) != "1" {
		t.Skip("set " + nativeShutdownOptIn + "=1 to run with headless Mutter")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"close", "quit"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			// No service directories: a fixture cannot activate a notification daemon or a portal.
			bus := `<busconfig><type>session</type><listen>unix:path=` + filepath.Join(root, "bus") + `</listen>
<auth>EXTERNAL</auth><policy context="default"><allow send_destination="*"/>
<allow receive_sender="*"/><allow own="*"/></policy></busconfig>`
			if err := os.WriteFile(filepath.Join(root, "bus.conf"), []byte(bus), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/usr/bin/dbus-run-session", "--dbus-daemon=/usr/bin/dbus-daemon", "--config-file=bus.conf", "--", "/bin/sh", "-eu", "-c", nativeShutdownCompositor, "shutdown-smoke", exe, action)
			cmd.Dir = root
			cmd.Env = []string{
				"PATH=/usr/bin:/bin", "HOME=" + root, "XDG_RUNTIME_DIR=" + root,
				"XDG_CONFIG_HOME=" + filepath.Join(root, "config"), "XDG_DATA_HOME=" + filepath.Join(root, "data"),
				"XDG_CACHE_HOME=" + filepath.Join(root, "cache"), "XDG_STATE_HOME=" + filepath.Join(root, "state"),
				"DBUS_SYSTEM_BUS_ADDRESS=unix:path=" + filepath.Join(root, "no-system-bus"),
				"GSETTINGS_BACKEND=memory", "GTK_A11Y=none", "NO_AT_BRIDGE=1",
				"WAILS_FLUIDUI_SOFTWARE=1", "LIBGL_ALWAYS_SOFTWARE=1", "GALLIUM_DRIVER=llvmpipe", "LP_NUM_THREADS=2",
				"__EGL_VENDOR_LIBRARY_FILENAMES=/usr/share/glvnd/egl_vendor.d/50_mesa.json",
			}
			// The shell reaps Mutter, and dbus-run-session reaps its daemon. On a
			// timeout kill only this test's process group, not just its leader.
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
			cmd.WaitDelay = time.Second
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("isolated native %s: %v (context: %v)\n%s", action, err, ctx.Err(), output)
			}
			for _, line := range strings.Split(string(output), "\n") {
				if strings.HasPrefix(line, "Idle sample:") {
					t.Log(line)
				}
			}
		})
	}
}

const nativeShutdownCompositor = `
/usr/bin/mutter --wayland --headless --no-x11 --virtual-monitor=1280x900 --wayland-display=wayland-smoke &
compositor=$!
trap 'kill "$compositor" 2>/dev/null || :; wait "$compositor" || :' EXIT
attempt=0
while [ ! -S "$XDG_RUNTIME_DIR/wayland-smoke" ]; do
    if ! kill -0 "$compositor" 2>/dev/null; then
        echo 'headless Mutter exited before creating its Wayland socket' >&2
        exit 1
    fi
    if [ "$attempt" -ge 100 ]; then
        echo 'headless Mutter did not create its Wayland socket within five seconds' >&2
        exit 1
    fi
    attempt=$((attempt + 1))
    sleep 0.05
done
WAYLAND_DISPLAY=wayland-smoke GDK_BACKEND=wayland ZARLCODE_NATIVE_SHUTDOWN_TEST=1 ZARLCODE_NATIVE_SHUTDOWN_FIXTURE="$2" "$1"
`

// Wails must run on the initial thread. Intercept only the isolated child
// before the testing worker starts, without changing the shared TestMain.
func init() {
	action := os.Getenv("ZARLCODE_NATIVE_SHUTDOWN_FIXTURE")
	if os.Getenv(nativeShutdownOptIn) != "1" || (action != "close" && action != "quit") {
		return
	}
	root := os.Getenv("XDG_RUNTIME_DIR")
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if root == "" || os.Getenv("HOME") != root || os.Getenv("DISPLAY") != "" ||
		os.Getenv("WAYLAND_DISPLAY") != "wayland-smoke" || os.Getenv("WAYLAND_SOCKET") != "" ||
		os.Getenv("DBUS_SYSTEM_BUS_ADDRESS") != "unix:path="+filepath.Join(root, "no-system-bus") ||
		!strings.HasPrefix(address+",", "unix:path="+filepath.Join(root, "bus")+",") {
		fmt.Fprintln(os.Stderr, "refusing to run the native shutdown fixture outside its isolated display and bus")
		os.Exit(1)
	}
	if err := nativeShutdown(root, action); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func nativeShutdown(root, action string) error {
	const draft = "unsent shutdown smoke draft"
	const dialog = "shutdown-dialog"
	var step, vetoes, approvals, reveals, retries atomic.Int32
	var closed atomic.Bool
	watchdog := time.AfterFunc(9*time.Second, func() {
		fmt.Fprintf(os.Stderr, "native %s stalled at step %d (vetoes=%d approvals=%d reveals=%d retries=%d)\n", action, step.Load(), vetoes.Load(), approvals.Load(), reveals.Load(), retries.Load())
		os.Exit(1)
	})
	defer watchdog.Stop()

	var app *application.App
	var win application.Window
	retry := func(fn func()) { retries.Add(1); application.InvokeAsync(fn) }
	gate := ui.NewShutdownGate(
		func() { retry(win.Close) }, func() { retry(app.Quit) },
		func() { reveals.Add(1); application.InvokeAsync(win.Focus) },
	)
	decision := func(allowed bool) bool {
		if allowed {
			approvals.Add(1)
		} else {
			vetoes.Add(1)
		}
		return allowed
	}
	app = application.New(application.Options{Name: "zarlcode shutdown fixture", ShouldQuit: func() bool {
		allowed := gate.ShouldQuit()
		if action == "quit" || !allowed { // close can auto-quit after its view has detached
			decision(allowed)
		}
		return allowed
	}})
	content := window.Retained(func() (*window.View, error) {
		v, err := ui.NewSessionsWithShutdown(session.Launch{Root: root}, session.Luna, "", gate)
		if err != nil {
			return nil, err
		}
		u := v.UI
		request, button := win.Close, "Close anyway"
		if action == "quit" {
			request, button = app.Quit, "Quit anyway"
		}
		update, closeView := v.Update, v.Close
		v.Close = func() { closeView(); closed.Store(true) }
		// Sample an untouched native window once, before forcing the faster
		// cadence required by the interactive close/quit fixture. Idle wakeups
		// come from the real view or the two sampling deadlines, not a ticker.
		originalNext := v.NextUpdate
		var cpuStart syscall.Rusage
		var start time.Time
		deadline := time.Now().Add(700 * time.Millisecond)
		sampling := action == "close"
		v.NextUpdate = func() time.Duration {
			if !sampling {
				return 30 * time.Millisecond
			}
			wait := max(0, time.Until(deadline))
			if next := originalNext(); next >= 0 {
				return min(next, wait)
			}
			return wait
		}
		v.Update = func() bool {
			changed := update()
			if sampling {
				now := time.Now()
				if now.Before(deadline) {
					return changed
				}
				if start.IsZero() {
					if err := syscall.Getrusage(syscall.RUSAGE_SELF, &cpuStart); err != nil {
						panic(err)
					}
					start, deadline = now, now.Add(2*time.Second)
					return changed
				}
				var end syscall.Rusage
				if err := syscall.Getrusage(syscall.RUSAGE_SELF, &end); err != nil {
					panic(err)
				}
				cpu := end.Utime.Nano() + end.Stime.Nano() - cpuStart.Utime.Nano() - cpuStart.Stime.Nano()
				elapsed := now.Sub(start)
				fmt.Printf("Idle sample: %.2f%% of one core over %v, process peak RSS %.1f MiB (software rendering)\n",
					100*float64(cpu)/float64(elapsed), elapsed.Round(time.Millisecond), float64(end.Maxrss)/1024)
				sampling = false
			}
			text := func(id string) string {
				for _, w := range u.Inspect() {
					if w.ID == id {
						return w.Text
					}
				}
				return ""
			}
			prompt := func() bool {
				w, ok := u.Lookup(dialog)
				return ok && u.Visible(dialog) && u.Focused() == "shutdown-cancel" &&
					strings.Contains(w.Content, "Unsent drafts") && text("shutdown-confirm") == button
			}
			switch step.Load() {
			case 0: // Compose but never submit or start a provider.
				if u.Visible("draft") && u.FocusWidget("draft") {
					u.TextInput(draft)
					step.Add(1)
				}
			case 1:
				if text("draft") == draft {
					step.Add(1)
					application.InvokeAsync(request)
				}
			case 2:
				if prompt() && vetoes.Load() == 1 {
					step.Add(1)
					application.InvokeAsync(request)
				}
			case 3: // A repeat is vetoed and leaves the same Cancel default.
				if vetoes.Load() == 2 && reveals.Load() == 1 && prompt() {
					u.KeyDown(f.KeyEnter, false)
					u.KeyUp(f.KeyEnter, false)
					step.Add(1)
				}
			case 4:
				if !u.Visible(dialog) && text("draft") == draft && retries.Load() == 0 {
					step.Add(1)
					application.InvokeAsync(request)
				}
			case 5:
				if b, ok := u.Bounds("shutdown-confirm"); ok && b.W > 0 && b.H > 0 &&
					prompt() && vetoes.Load() == 3 && reveals.Load() == 2 {
					step.Add(1)
					x, y := b.X+b.W/2, b.Y+b.H/2
					u.PointerDown(x, y)
					u.PointerUp(x, y)
				}
			}
			return changed
		}
		return v, nil
	})
	win = app.Window.NewFluidUIWindow(application.FluidUIWindowOptions{Title: "zarlcode shutdown smoke", Width: 1200, Height: 800, Content: content})
	win.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if !decision(gate.ShouldClose()) {
			event.Cancel()
		}
	})
	if err := app.Run(); err != nil {
		return fmt.Errorf("run native %s fixture: %w", action, err)
	}
	if step.Load() != 6 || vetoes.Load() != 3 || approvals.Load() != 1 || reveals.Load() != 2 || retries.Load() != 1 || !closed.Load() {
		return fmt.Errorf("native %s did not close after confirmation: step=%d vetoes=%d approvals=%d reveals=%d retries=%d view closed=%t",
			action, step.Load(), vetoes.Load(), approvals.Load(), reveals.Load(), retries.Load(), closed.Load())
	}
	return nil
}
