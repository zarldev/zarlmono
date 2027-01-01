//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package recovery_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/recovery"
)

func TestPrivateSnapshots(t *testing.T) {
	config, root := t.TempDir(), t.TempDir()
	s, err := recovery.Open(config, root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if other, err := recovery.Open(config, root); err == nil {
		other.Close()
		t.Fatal("second window acquired recovery")
	}
	state := recovery.State{Tabs: []recovery.Tab{{ID: "id"}, {Draft: "\nprivate text α"}}, Active: 1, Inspector: 430}
	if err := s.Save(state); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(config, "zarlcode-desktop", "recovery", "*", "window.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("snapshot files: %v, %v", files, err)
	}
	path := files[0]
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("snapshot permissions: %v, %v", info, err)
	}
	if recovery.Exists(config, t.TempDir()) {
		t.Fatal("state visible to another workspace")
	}
	for _, invalid := range []recovery.State{
		{Active: 9}, {Tabs: make([]recovery.Tab, recovery.Limit+1)}, {Expanded: -1},
		{Tabs: []recovery.Tab{{ID: "dup"}, {ID: "dup"}}}, {Tabs: []recovery.Tab{{Draft: strings.Repeat("X", 2<<20)}}},
	} {
		if err := s.Save(invalid); err == nil {
			t.Fatal("accepted invalid snapshot")
		}
		if got, err := s.Read(); err != nil || !reflect.DeepEqual(got, state) {
			t.Fatalf("last good snapshot damaged: %+v %v", got, err)
		}
	}
	for _, invalid := range []string{`{"version":`, `{"version":1,"workspace":"/elsewhere"}`, `{"version":2}`} {
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); err == nil {
			t.Fatal("read corrupt or foreign snapshot")
		}
	}
	if err := s.Forget(); err != nil || recovery.Exists(config, root) {
		t.Fatalf("forget: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "other"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(); err == nil {
		t.Fatal("followed snapshot symlink")
	}
}
