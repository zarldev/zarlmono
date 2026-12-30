//go:build unix

package extensions_test

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLoadRejectsFIFO(t *testing.T) {
	dir := makeExtensionsDir(t, setUserConfig(t))
	if err := unix.Mkfifo(filepath.Join(dir, "blocked.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	requireInvalid(t, `extension manifest "blocked.json"`, "special entry")
}
