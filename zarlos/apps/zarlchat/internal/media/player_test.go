package media_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/media"
)

func TestPlayerUsesMemoryFDAndJoinsOnClose(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "fake-mpv")
	ready := filepath.Join(dir, "ready")
	script := "#!/bin/sh\ntest -r /proc/self/fd/3 || exit 7\nprintf ready > \"$ZARLCHAT_PLAYER_READY\"\nexec sleep 60\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ZARLCHAT_PLAYER_READY", ready)
	ctx := t.Context()
	p := media.New(ctx, binary)
	result := make(chan error, 1)
	go func() { result <- p.Play(ctx, []byte("offline video fixture")) }()
	defer func() {
		p.Close()
		select {
		case <-result:
		default:
		}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("player did not receive seekable fd")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("player goroutine not joined")
	}
	if err := p.Play(ctx, []byte("video")); !errors.Is(err, context.Canceled) {
		t.Fatal("play after close")
	}
}
func TestMissingPlayerAndLimits(t *testing.T) {
	ctx := t.Context()
	p := media.New(ctx, filepath.Join(t.TempDir(), "not-installed"))
	defer p.Close()
	if p.Available() == nil {
		t.Fatal("missing player accepted")
	}
	if p.Play(ctx, nil) == nil {
		t.Fatal("empty media accepted")
	}
}
