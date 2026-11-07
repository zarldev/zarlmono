package whatsapp_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/providers/whatsapp"
)

func TestStartupResumeNeverStartsFreshPairing(t *testing.T) {
	for _, existingEmptyDatabase := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "expired-empty"}[existingEmptyDatabase], func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "profile")
			if existingEmptyDatabase {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "session.db"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			c := whatsapp.New(t.Context(), dir)
			defer c.Close()
			if err := c.Resume(t.Context()); err != nil {
				t.Fatal(err)
			}
			state := c.Snapshot()
			if state.Connected || state.Busy || state.QR != "" {
				t.Fatalf("startup initiated pairing: %+v", state)
			}
			if !existingEmptyDatabase {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("fresh startup created a profile")
				}
			}
		})
	}
}
