//go:build linux && cgo && ghostty

package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"golang.org/x/sys/unix"
)

// ConfiguredShell returns the executable selected by the user's environment,
// falling back to Bash and then POSIX sh when it is unavailable.
func ConfiguredShell() string {
	if shell := os.Getenv("SHELL"); shell != "" {
		if path, err := exec.LookPath(shell); err == nil {
			return path
		}
	}
	if shell, err := exec.LookPath("bash"); err == nil {
		return shell
	}
	return "/bin/sh"
}

// Pane owns an interactive workspace terminal opened by the user. All calls
// run on the window thread. The model has no reference to this PTY.
type Pane struct {
	master     *os.File
	fd         int // Fd() restores blocking mode on a pollable os.File; obtain it only once.
	cmd        *exec.Cmd
	done       chan struct{}
	screen     *screen
	cols, rows uint16
	buffer     [16384]byte
	pending    []byte // bounded input awaiting a writable PTY
}

// Open starts an interactive login shell using the user's configured shell.
// It preserves the existing sandbox policy and workspace ownership.
func Open(root string, cols, rows uint16, sb code.Sandboxer) (*Pane, error) {
	s, err := newScreen(cols, rows)
	if err != nil {
		return nil, err
	}
	shell := ConfiguredShell()
	cmd := exec.Command(shell, "-il")
	cmd.Dir = root
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "TERM=xterm-256color", "LANG=C.UTF-8", "HISTFILE=/dev/null", "PS1=\\w $ ", "HOME=" + os.Getenv("HOME"), "SHELL=" + shell}
	if sb != nil {
		if err := sb.Sandbox(cmd); err != nil {
			s.close()
			return nil, fmt.Errorf("configure terminal sandbox: %w", err)
		}
	}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		s.close()
		return nil, fmt.Errorf("open terminal PTY: %w", err)
	}
	p := &Pane{master: master, cmd: cmd, done: make(chan struct{}), screen: s, cols: cols, rows: rows}
	go func() { defer close(p.done); _ = cmd.Wait() }()
	p.fd = int(master.Fd())
	if err := unix.SetNonblock(p.fd, true); err != nil {
		p.Close()
		return nil, fmt.Errorf("configure PTY: %w", err)
	}
	return p, nil
}

// Resize updates the Ghostty VT and child terminal dimensions.
func (p *Pane) Resize(cols, rows uint16) error {
	if cols == p.cols && rows == p.rows {
		return nil
	}
	if err := p.screen.resize(cols, rows); err != nil {
		return err
	}
	if err := unix.IoctlSetWinsize(p.fd, unix.TIOCSWINSZ, &unix.Winsize{Col: cols, Row: rows}); err != nil {
		return fmt.Errorf("resize PTY: %w", err)
	}
	p.cols, p.rows = cols, rows
	return nil
}

// Send enqueues explicit keyboard input, bounded to one MiB when the PTY stalls.
func (p *Pane) Send(text string) error {
	if len(text) > 1<<20-len(p.pending) {
		return errors.New("terminal input queue full")
	}
	p.pending = append(p.pending, text...)
	return p.flushInput()
}

func (p *Pane) flushInput() error {
	for len(p.pending) > 0 {
		n, err := unix.Write(p.fd, p.pending)
		if n > 0 {
			p.pending = p.pending[n:]
		}
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("write terminal input: %w", err)
		}
		if n == 0 {
			return nil
		}
	}
	p.pending = nil
	return nil
}

// Poll advances the Ghostty VT and returns ordered raw bytes for the UI renderer.
func (p *Pane) Poll() (data string, changed, ended bool) {
	_ = p.flushInput()
	for range 4 {
		n, err := unix.Read(p.fd, p.buffer[:])
		if errors.Is(err, syscall.EAGAIN) {
			break
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil || n <= 0 {
			ended = true
			break
		}
		p.screen.feed(p.buffer[:n])
		data += string(p.buffer[:n])
		changed = true
	}
	return
}

// ScreenText projects the Ghostty VT for diagnostics and PTY tests.
func (p *Pane) ScreenText() string { return p.screen.text(int(p.rows)) }

// Close disconnects the controlling terminal, stops the shell and joins its reaper.
func (p *Pane) Close() {
	_ = p.master.Close()
	_ = p.cmd.Process.Kill()
	<-p.done
	p.screen.close()
}
