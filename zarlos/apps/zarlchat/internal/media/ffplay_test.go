package media_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/media"
)

func TestInstalledFFplayMemoryPlayback(t *testing.T) {
	if os.Getenv("ZARLCHAT_TEST_FFPLAY") != "1" {
		t.Skip("opt-in headless local-player integration")
	}
	for _, binary := range []string{"ffmpeg", "ffplay"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skip(binary + " is not installed")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "fixture.mp4")
	command := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin", "-f", "lavfi", "-i", "color=c=blue:s=96x64:r=5:d=0.4", "-c:v", "mpeg4", "-an", "-y", path)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("generate fixture: %v: %s", err, output)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SDL_VIDEODRIVER", "dummy")
	t.Setenv("SDL_AUDIODRIVER", "dummy")
	t.Setenv("SDL_RENDER_DRIVER", "software")
	player := media.New(ctx, "ffplay")
	defer player.Close()
	if err := player.Play(ctx, data); err != nil {
		t.Fatal(err)
	}
}
func TestDefaultPlayerFallsBackToInstalledFFplay(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "ffplay")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx := t.Context()
	player := media.New(ctx, "mpv")
	defer player.Close()
	if err := player.Available(); err != nil {
		t.Fatal("ffplay fallback unavailable", err)
	}
	if err := player.Play(ctx, []byte("offline fixture")); err != nil {
		t.Fatal("fallback not used", err)
	}
}
