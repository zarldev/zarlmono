package playback_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

func TestRestoreRequiresExistingUsableCredentialsBeforeNetwork(t *testing.T) {
	for _, contents := range []string{"", "not an encrypted session"} {
		t.Run(contents, func(t *testing.T) {
			dir := t.TempDir()
			if contents != "" {
				if err := os.WriteFile(filepath.Join(dir, "session.enc"), []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			e := playback.New(dir)
			t.Cleanup(func() {
				if err := e.Close(); err != nil {
					t.Error(err)
				}
			})
			if err := e.Restore(t.Context(), "fixture passphrase"); err == nil {
				t.Fatal("restore accepted unavailable credentials")
			}
			if e.Snapshot().Ready {
				t.Fatal("restore created connected resources")
			}
		})
	}
}
