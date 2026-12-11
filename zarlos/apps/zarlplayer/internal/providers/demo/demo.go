package demo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	demoAlbum   = "Offline fixtures"
	demoAccount = "demo"
	demoCover   = "demo://cover"
)

// Demo is an explicit offline fixture transport. It never authenticates or
// opens audio; the UI must display Demo mode rather than claim real playback.
type Demo struct {
	mu        sync.Mutex
	state     music.Playback
	started   time.Time
	playlists []music.Playlist
	closed    bool
}

func NewDemo() *Demo {
	tracks := []music.Track{
		{URI: "spotify:track:0000000000000000000001", Title: "Midnight Signal", Artist: "Night Instrument", Album: demoAlbum, ImageURL: demoCover, DurationMS: 246000},
		{URI: "spotify:track:0000000000000000000002", Title: "A Small Bright Thing", Artist: "Signal / Noise", Album: demoAlbum, ImageURL: demoCover, DurationMS: 193000},
		{URI: "spotify:track:0000000000000000000003", Title: "Still Here — 静かな夜", Artist: "Long-form Artist", Album: demoAlbum, ImageURL: demoCover, DurationMS: 287000},
	}
	return &Demo{state: music.Playback{Volume: 70, Ready: true, Account: demoAccount, Repeat: "off"}, playlists: []music.Playlist{
		{ID: "spotify:playlist:0000000000000000000001", Name: "Weekly — cached fixture", ImageURL: demoCover, Description: "DEMO: no Spotify requests, no audio output", Version: "fixture-1", Tracks: tracks, FetchedAt: time.Now(), NextCheck: time.Now().Add(7 * 24 * time.Hour)},
		{ID: "spotify:playlist:0000000000000000000002", Name: "Night rotation", ImageURL: demoCover, Description: "DEMO: keyboard and layout fixture", Version: "fixture-1", Tracks: append([]music.Track(nil), tracks[1:]...), FetchedAt: time.Now(), NextCheck: time.Now().Add(time.Hour)},
	}}
}
func (d *Demo) Fixtures() []music.Playlist { return append([]music.Playlist(nil), d.playlists...) }
func (d *Demo) Snapshot() music.Playback {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state.Playing {
		position := time.Since(d.started).Milliseconds()
		if position >= d.state.Track.DurationMS {
			position = d.state.Track.DurationMS
			d.state.Playing = false
			d.state.Ended = true
		}
		d.state.PositionMS = position
	}
	return d.state
}
func (d *Demo) Connect(context.Context, string, func(music.AuthCode)) error {
	return errors.New("demo is offline: restart without --demo for real playback setup")
}
func (d *Demo) Play(ctx context.Context, t music.Track) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("demo closed")
	}
	d.state.Track = t
	d.state.Playing = true
	d.state.PositionMS = 0
	d.state.Ended = false
	d.state.Generation++
	d.started = time.Now()
	return nil
}
func (d *Demo) Pause(ctx context.Context) error {
	state := d.Snapshot()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state.PositionMS = state.PositionMS
	d.state.Playing = false
	return ctx.Err()
}
func (d *Demo) Resume(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.state.Track.URI == "" {
		return errors.New("choose a fixture track")
	}
	d.started = time.Now().Add(-time.Duration(d.state.PositionMS) * time.Millisecond)
	d.state.Playing = true
	d.state.Ended = false
	return ctx.Err()
}
func (d *Demo) Seek(ctx context.Context, ms int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state.PositionMS = ms
	d.started = time.Now().Add(-time.Duration(ms) * time.Millisecond)
	d.state.Ended = false
	return ctx.Err()
}
func (d *Demo) SetVolume(ctx context.Context, v int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state.Volume = v
	return ctx.Err()
}
func (d *Demo) Resolve(ctx context.Context, id string) (music.Playlist, error) {
	if err := ctx.Err(); err != nil {
		return music.Playlist{}, err
	}
	for _, p := range d.playlists {
		if p.ID == id {
			return p, nil
		}
	}
	return music.Playlist{}, fmt.Errorf("demo has no fixture for %s", strings.TrimSpace(id))
}
func (d *Demo) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.state.Playing = false
	return nil
}
