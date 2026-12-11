// Package media owns explicitly requested local video playback.
package media

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// Player owns and joins its local video subprocesses. Media is passed through a
// seekable anonymous memory file, never a persistent plaintext temporary file.
type Player struct {
	ctx     context.Context
	cancel  context.CancelFunc
	binary  string
	mu      sync.Mutex
	wg      sync.WaitGroup
	closed  bool
	playing bool
}

// New constructs a player without starting a process or accessing media.
func New(parent context.Context, binary string) *Player {
	ctx, cancel := context.WithCancel(parent)
	return &Player{ctx: ctx, cancel: cancel, binary: binary}
}

// Available reports whether the configured local player is installed.
func (p *Player) Available() error { _, _, err := p.resolve(); return err }
func (p *Player) resolve() (string, bool, error) {
	if path, err := exec.LookPath(p.binary); err == nil {
		return path, filepath.Base(p.binary) == "ffplay", nil
	}
	if p.binary == "mpv" {
		if path, err := exec.LookPath("ffplay"); err == nil {
			return path, true, nil
		}
	}
	return "", false, errors.New("install mpv or ffplay for local video playback")
}

// Play runs once, with configs, scripts and network helpers disabled. Closing the
// Player or cancelling ctx kills and reaps the process before Play returns.
func (p *Player) Play(ctx context.Context, data []byte) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return context.Canceled
	}
	if p.playing {
		p.mu.Unlock()
		return errors.New("a video is already playing")
	}
	p.playing = true
	p.wg.Add(1)
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.playing = false; p.mu.Unlock(); p.wg.Done() }()
	if len(data) == 0 || len(data) > 64<<20 {
		return errors.New("invalid video size")
	}
	binary, ffplay, err := p.resolve()
	if err != nil {
		return err
	}
	fd, err := unix.MemfdCreate("zarlchat-video", unix.MFD_CLOEXEC)
	if err != nil {
		return fmt.Errorf("create anonymous video buffer: %w", err)
	}
	file := os.NewFile(uintptr(fd), "zarlchat-video")
	defer file.Close()
	if _, err = file.Write(data); err != nil {
		return fmt.Errorf("buffer video: %w", err)
	}
	if _, err = file.Seek(0, 0); err != nil {
		return err
	}
	op, cancel := context.WithCancel(p.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	args := []string{"--no-config", "--load-scripts=no", "--ytdl=no", "--input-terminal=no", "--terminal=no", "--keep-open=no", "--force-window=yes", "--demuxer-lavf-o=protocol_whitelist=[fd,pipe]", "--", "fd://3"}
	if ffplay {
		args = []string{"-hide_banner", "-loglevel", "error", "-autoexit", "-window_title", "zarlchat video", "-protocol_whitelist", "fd,pipe", "-fd", "3", "-i", "fd:"}
	}
	command := exec.CommandContext(op, binary, args...)
	command.ExtraFiles = []*os.File{file}
	if err := command.Run(); err != nil {
		if op.Err() != nil {
			return op.Err()
		}
		return errors.New("local video player exited with an error")
	}
	return nil
}

// Close cancels playback and waits for every started process to be reaped.
func (p *Player) Close() error {
	p.mu.Lock()
	p.closed = true
	p.cancel()
	p.mu.Unlock()
	p.wg.Wait()
	return nil
}
