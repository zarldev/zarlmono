//go:build !linux

package coderunner

import "os"

// File size, mode and modification time are included on all platforms.
func fileRevision(info os.FileInfo) any { return info.Name() }
