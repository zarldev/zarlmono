package main_test

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/zexec"
)

func TestFetchSignalsStopOwnedDisplay(t *testing.T) {
	binary := buildCLI(t)
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			directory := t.TempDir()
			// The measurement probe returns immediately. Only the final display
			// reports its process identity, then blocks until canceled.
			script := "#!/bin/sh\ncase \"$1\" in --logo) exit 0;; esac\nprintf '%s\\n' \"$$\"\nexec /bin/sleep 60\n"
			if err := os.WriteFile(filepath.Join(directory, "fastfetch"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { reader.Close(); writer.Close() })
			if err := reader.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "fetch", "--pipe")
			cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "PATH="+directory, "COLUMNS=80")
			cmd.Stdout, cmd.Stderr = writer, writer
			cmd.WaitDelay = time.Second
			zexec.StartProcessGroup(cmd)
			cmd.Cancel = func() error { return zexec.KillProcessGroup(cmd) }
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waited := false
			defer func() {
				_ = zexec.KillProcessGroup(cmd)
				if !waited {
					_ = cmd.Wait()
				}
			}()
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			line, err := bufio.NewReader(reader).ReadString('\n')
			if err != nil {
				t.Fatalf("wait for display: %v", err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(line))
			if err != nil || pid <= 0 {
				t.Fatalf("invalid display process: %q: %v", line, err)
			}
			// Also own the discovered display group if the implementation regresses.
			defer func() { _ = syscall.Kill(-pid, syscall.SIGKILL) }()
			if err := cmd.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			waited = true
			var exit *exec.ExitError
			if !errors.As(err, &exit) || ctx.Err() != nil {
				t.Fatalf("signal did not promptly end display: %v, context=%v", err, ctx.Err())
			}
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Fatalf("display was not killed and reaped: %v", err)
			}
		})
	}
}
