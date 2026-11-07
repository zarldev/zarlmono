package mpris_test

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/zexec"
)

// privateSessionBus gives each control test a real isolated bus, never the user's
// desktop bus. Its process group is stopped and joined after server cleanup.
func privateSessionBus(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	t.Cleanup(func() { _ = writer.Close() })
	if err := reader.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(ctx, "dbus-daemon", "--session", "--nofork", "--print-address=1")
	command.Stdout = writer
	command.WaitDelay = time.Second
	zexec.StartProcessGroup(command)
	command.Cancel = func() error { return zexec.KillProcessGroup(command) }
	if err := command.Start(); err != nil {
		t.Fatalf("start private D-Bus (dbus-daemon is a test prerequisite): %v", err)
	}
	t.Cleanup(func() {
		cancel()
		_ = zexec.KillProcessGroup(command)
		var exit *exec.ExitError
		if err := command.Wait(); err != nil && !errors.As(err, &exit) && !errors.Is(err, context.Canceled) {
			t.Errorf("wait for private D-Bus: %v", err)
		}
	})
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(reader)
	if !scanner.Scan() {
		t.Fatalf("read private D-Bus address: %v", scanner.Err())
	}
	address := scanner.Text()
	if !strings.HasPrefix(address, "unix:") {
		t.Fatalf("unexpected private D-Bus address: %q", address)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", address)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
}
