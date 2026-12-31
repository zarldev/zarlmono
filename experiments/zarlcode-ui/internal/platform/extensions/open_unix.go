//go:build unix

package extensions

import (
	"fmt"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

// openChild accepts one name relative to a pinned directory, never a path.
func openChild(dir *os.File, name string, kind os.FileMode) (*os.File, error) {
	parent := int(dir.Fd())
	defer runtime.KeepAlive(dir)

	var before unix.Stat_t
	if err := unix.Fstatat(parent, name, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}
	expected := uint32(unix.S_IFREG)
	flags := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_NOCTTY
	if kind == os.ModeDir {
		expected = unix.S_IFDIR
		flags |= unix.O_DIRECTORY
	}
	if uint32(before.Mode)&unix.S_IFMT != expected {
		return nil, fmt.Errorf("%w: expected a directory or regular file, not a link or special entry", ErrInvalid)
	}

	// The name may change after Fstatat. O_NOFOLLOW rejects links atomically;
	// O_NONBLOCK and O_NOCTTY protect the open if a special file is substituted.
	fd, err := unix.Openat(parent, name, flags, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	var after unix.Stat_t
	if err := unix.Fstat(fd, &after); err != nil {
		file.Close()
		return nil, err
	}
	if uint32(after.Mode)&unix.S_IFMT != expected || before.Dev != after.Dev || before.Ino != after.Ino {
		file.Close()
		return nil, fmt.Errorf("%w: extension entry changed while opening", ErrInvalid)
	}
	return file, nil
}
