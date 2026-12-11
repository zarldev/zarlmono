package mpris_test

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/mpris"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Run only inside a dbus-run-session private bus.
func TestPrivateSessionBus(t *testing.T) {
	if os.Getenv("ZARLPLAYER_TEST_DBUS") != "1" {
		t.Skip("requires private dbus-run-session")
	}
	f := &fakeService{state: music.Playback{Track: music.Track{URI: "spotify:track:abc", Title: "First", DurationMS: 10000}, Volume: 30}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s, err := mpris.Start(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := mpris.Start(ctx, f); err == nil {
		t.Fatal("second owner accepted")
	}
	client, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	obj := client.Object("org.mpris.MediaPlayer2.zarlplayer", dbus.ObjectPath("/org/mpris/MediaPlayer2"))
	const player = "org.mpris.MediaPlayer2.Player"
	const props = "org.freedesktop.DBus.Properties"
	call := func(method string, args ...any) {
		t.Helper()
		cctx, done := context.WithTimeout(ctx, 2*time.Second)
		defer done()
		if err := obj.CallWithContext(cctx, player+"."+method, 0, args...).Err; err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	probeCtx, probeDone := context.WithTimeout(ctx, time.Second)
	if err := obj.CallWithContext(probeCtx, player+".Close", 0).Err; err == nil {
		t.Fatal("Close exposed on player interface")
	}
	probeDone()
	call("Play")
	call("Pause")
	call("PlayPause")
	call("Next")
	call("Previous")
	call("Seek", int64(1000000))
	metadata, metaErr := s.Get(player, "Metadata")
	if metaErr != nil {
		t.Fatal(metaErr)
	}
	trackID := metadata.Value().(map[string]dbus.Variant)["mpris:trackid"].Value().(dbus.ObjectPath)
	call("SetPosition", trackID, int64(2000000))
	cctx, done := context.WithTimeout(ctx, 2*time.Second)
	if err := obj.CallWithContext(cctx, props+".Set", 0, player, "Volume", dbus.MakeVariant(0.8)).Err; err != nil {
		t.Fatal(err)
	}
	done()
	if f.Snapshot().Volume != 80 {
		t.Fatal("volume not applied")
	}
	f.mu.Lock()
	f.state.Track.Title = "Updated"
	f.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for {
		cctx, done := context.WithTimeout(ctx, 2*time.Second)
		var variant dbus.Variant
		err := obj.CallWithContext(cctx, props+".Get", 0, player, "Metadata").Store(&variant)
		done()
		if err != nil {
			t.Fatal(err)
		}
		if variant.Value().(map[string]dbus.Variant)["xesam:title"].Value() == "Updated" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("metadata not updated")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	replacement, err := mpris.Start(ctx, f)
	if err != nil {
		t.Fatalf("name not released: %v", err)
	}
	defer replacement.Close()
	if err := replacement.Close(); err != nil {
		t.Fatal(err)
	}
	blocking := &fakeService{entered: make(chan struct{})}
	active, err := mpris.Start(ctx, blocking)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan *dbus.Error, 1)
	go func() { finished <- active.Pause() }()
	select {
	case <-blocking.entered:
	case <-time.After(time.Second):
		t.Fatal("action did not start")
	}
	closed := make(chan error, 1)
	go func() { closed <- active.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not cancel action")
	}
	if err := <-finished; err == nil {
		t.Fatal("in-flight action was not cancelled")
	}
	if err := active.Pause(); err == nil {
		t.Fatal("action admitted after Close")
	}
}

func TestPrivateSessionArtworkCleanup(t *testing.T) {
	if os.Getenv("ZARLPLAYER_TEST_DBUS") != "1" {
		t.Skip("requires private dbus-run-session")
	}
	_, f := newArtworkTest(t)
	f.data = pngBytes
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s, err := mpris.Start(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	client, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var publishedPath string
	for {
		var metadata dbus.Variant
		err := client.Object("org.mpris.MediaPlayer2.zarlplayer", dbus.ObjectPath("/org/mpris/MediaPlayer2")).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.mpris.MediaPlayer2.Player", "Metadata").Store(&metadata)
		if err != nil {
			t.Fatal(err)
		}
		uri := metadata.Value().(map[string]dbus.Variant)["mpris:artUrl"].Value().(string)
		if strings.HasPrefix(uri, "file://") {
			u, err := url.Parse(uri)
			if err != nil {
				t.Fatal(err)
			}
			publishedPath = u.Path
			if data, err := os.ReadFile(u.Path); err != nil || string(data) != string(pngBytes) {
				t.Fatalf("published artwork: %q %v", data, err)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("local artwork was not published")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(publishedPath)); !os.IsNotExist(err) {
		t.Fatalf("Server.Close retained artwork directory: %v", err)
	}
	v, dbErr := s.Get("org.mpris.MediaPlayer2.Player", "Metadata")
	if dbErr != nil {
		t.Fatal(dbErr)
	}
	if got := v.Value().(map[string]dbus.Variant)["mpris:artUrl"].Value(); got != f.Snapshot().Track.ImageURL {
		t.Fatalf("Server.Close retained artwork URI: %q", got)
	}
}
