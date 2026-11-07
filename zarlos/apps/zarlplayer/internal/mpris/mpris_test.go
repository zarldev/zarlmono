package mpris_test

import (
	"context"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/mpris"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type fakeService struct {
	mu      sync.Mutex
	state   music.Playback
	actions []music.Action
	entered chan struct{}
}

func (f *fakeService) Snapshot() music.Playback { f.mu.Lock(); defer f.mu.Unlock(); return f.state }
func (f *fakeService) Action(ctx context.Context, a music.Action) error {
	if f.entered != nil {
		close(f.entered)
		<-ctx.Done()
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, a)
	switch a.Kind {
	case "toggle":
		f.state.Playing = !f.state.Playing
	case "resume":
		f.state.Playing = true
	case "pause":
		f.state.Playing = false
	case "volume":
		f.state.Volume = int(a.Value)
	case "seek":
		f.state.PositionMS = a.Value
	}
	return nil
}
func (*fakeService) Library(context.Context) ([]music.Playlist, error) { return nil, nil }
func (*fakeService) Open(context.Context, string, bool) (music.Playlist, error) {
	return music.Playlist{}, nil
}
func (*fakeService) Search(context.Context, string) ([]music.Track, error)       { return nil, nil }
func (*fakeService) Play(context.Context, []music.Track, int) error              { return nil }
func (*fakeService) Connect(context.Context, string, func(music.AuthCode)) error { return nil }
func (*fakeService) Get(context.Context, music.Kind, string, music.Query) (music.Result, error) {
	return music.Result{}, music.ErrUnsupported
}
func (*fakeService) PlayEntity(context.Context, music.Kind, string, music.PlayOptions) (music.Playback, error) {
	return music.Playback{}, music.ErrUnsupported
}

func startTestServer(t *testing.T, f music.Service) *mpris.Server {
	t.Helper()
	privateSessionBus(t)
	s, err := mpris.Start(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func TestControlsAndProperties(t *testing.T) {
	f := &fakeService{state: music.Playback{Track: music.Track{URI: "spotify:track:123", Title: "Song", Artist: "Artist", Album: "Album", DurationMS: 120000}, Volume: 25}}
	s := startTestServer(t, f)
	for _, control := range []func() *dbus.Error{s.Play, s.Play, s.Pause, s.PlayPause, s.Next, s.Previous} {
		if err := control(); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Set("org.mpris.MediaPlayer2.Player", "Volume", dbus.MakeVariant(0.75)); err != nil {
		t.Fatal(err)
	}
	if got := f.Snapshot().Volume; got != 75 {
		t.Fatalf("volume=%d", got)
	}
}

func TestMetadataAndBounds(t *testing.T) {
	f := &fakeService{state: music.Playback{Track: music.Track{URI: "spotify:track:x", Title: "Title", Artist: "Singer", DurationMS: 5000}, PositionMS: 2000}}
	s := startTestServer(t, f)
	const player = "org.mpris.MediaPlayer2.Player"
	v, err := s.Get(player, "Metadata")
	if err != nil {
		t.Fatal(err)
	}
	m := v.Value().(map[string]dbus.Variant)
	if m["mpris:length"].Value() != int64(5000000) {
		t.Fatal(m)
	}
	if _, err := s.Get(player, "CanPlay"); err != nil {
		t.Fatal(err)
	}
	for _, ready := range []bool{false, true} {
		f.mu.Lock()
		f.state.Ready = ready
		f.mu.Unlock()
		for _, key := range []string{"CanControl", "CanPlay", "CanPause", "CanSeek", "CanGoNext", "CanGoPrevious"} {
			got, err := s.Get(player, key)
			if err != nil {
				t.Fatal(err)
			}
			if got.Value() != ready {
				t.Fatalf("%s = %v, ready = %v", key, got.Value(), ready)
			}
		}
	}
	if err := s.SetPosition(dbus.ObjectPath("/org/mpris/MediaPlayer2/Track/other"), 1000); err == nil {
		t.Fatal("wrong track accepted")
	}
	if err := s.SeekRelative(-3000000); err == nil {
		t.Fatal("negative seek accepted")
	}
	if err := s.Set(player, "Volume", dbus.MakeVariant(1.1)); err == nil {
		t.Fatal("invalid volume accepted")
	}
	f.mu.Lock()
	f.state.Track = music.Track{}
	f.mu.Unlock()
	if err := s.Play(); err == nil {
		t.Fatal("played without current track")
	}
}
