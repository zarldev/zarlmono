//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package recovery

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func lockDirectory(dir *os.Root) (*os.File, error) {
	file, err := dir.Open(".")
	if err != nil {
		return nil, fmt.Errorf("open recovery directory for locking: %w", err)
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("lock workspace recovery: %w", err)
	}
	return file, nil
}
