package coderunner

import (
	"os"
	"syscall"
)

// The inode and change clock catch atomic replacement and same-length writes
// with restored mtime. Access time is deliberately not part of the revision.
func fileRevision(info os.FileInfo) any {
	st := info.Sys().(*syscall.Stat_t)
	return []any{st.Dev, st.Ino, st.Ctim}
}
