package coderunner

import (
	"os"
	"syscall"
)

// The inode and change clock catch atomic replacement and same-length writes
// with restored mtime. Access time is deliberately not part of the revision.
func fileRevision(info os.FileInfo) any {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return nil
	}
	return []any{st.Dev, st.Ino, st.Ctim}
}
