//go:build linux && cgo && ghostty

package terminal_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/terminal"
	"github.com/zarldev/zarlmono/zkit/agent/sandbox"
)

func TestMain(m *testing.M) { sandbox.ExecShim(); os.Exit(m.Run()) }

func TestConfiguredShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	if got := terminal.ConfiguredShell(); got != "/bin/sh" {
		t.Fatalf("configured shell = %q, want /bin/sh", got)
	}
}

func TestGhosttyPTY(t *testing.T) {
	root := t.TempDir()
	sb, err := sandbox.New(sandbox.DefaultPolicy(root))
	if err != nil {
		t.Fatal(err)
	}
	p, err := terminal.Open(root, 80, 16, sb)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	var output string
	wait := func(want string) {
		t.Helper()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		deadline := time.After(4 * time.Second)
		for {
			_, changed, ended := p.Poll()
			if changed {
				output = p.ScreenText()
			}
			if strings.Contains(output, want) {
				return
			}
			if ended {
				t.Fatalf("early terminal exit: %q", output)
			}
			select {
			case <-tick.C:
			case <-deadline:
				t.Fatalf("missing %q: %q", want, output)
			}
		}
	}
	wait(" $")
	if err := p.Resize(87, 17); err != nil {
		t.Fatal(err)
	}
	if err := p.Send("printf '\\033[2J\\033[Hready-%d\\n' 123; stty size\r"); err != nil {
		t.Fatal(err)
	}
	wait("17 87")
	if !strings.Contains(output, "ready-123") || strings.Contains(output, "printf") || strings.Contains(output, "\033") {
		t.Fatalf("VT screen %q", output)
	}
	if err := p.Send("printf '\\033[?1049h\\033[Halt-%d' 456\r"); err != nil {
		t.Fatal(err)
	}
	wait("alt-456")
	if err := p.Send("printf '\\033[?1049l'\r"); err != nil {
		t.Fatal(err)
	}
	wait("ready-123")
}
