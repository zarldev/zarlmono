// Package mpris exposes the player on the user's session bus.
package mpris

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	name   = "org.mpris.MediaPlayer2.zarlplayer"
	path   = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	root   = "org.mpris.MediaPlayer2"
	player = "org.mpris.MediaPlayer2.Player"
	props  = "org.freedesktop.DBus.Properties"
)

// Server owns its private session-bus connection and its property publisher.
type Server struct {
	conn      *dbus.Conn
	service   music.Service
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	mu        sync.Mutex
	closed    bool
	actions   sync.WaitGroup // Add is guarded by mu; Close waits after closing admission.
	closeOnce sync.Once
	art       *ArtworkExport
	artDone   chan struct{}
	closeErr  error
}

// Start claims the MPRIS name without replacing or queueing behind another player.
func Start(ctx context.Context, service music.Service) (*Server, error) {
	if ctx == nil || service == nil {
		return nil, errors.New("mpris: context and service required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("mpris: session bus: %w", err)
	}
	var reply uint32
	err = conn.Object("org.freedesktop.DBus", "/org/freedesktop/DBus").CallWithContext(ctx,
		"org.freedesktop.DBus.RequestName", 0, name, dbus.NameFlagDoNotQueue).Store(&reply)
	if err != nil || dbus.RequestNameReply(reply) != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		if err != nil {
			return nil, fmt.Errorf("mpris: request name: %w", err)
		}
		return nil, errors.New("mpris: name already owned")
	}
	run, cancel := context.WithCancel(ctx)
	dir, err := artworkDir()
	if err != nil {
		cancel()
		_ = conn.Close()
		return nil, fmt.Errorf("mpris: artwork directory: %w", err)
	}
	s := &Server{conn: conn, service: service, ctx: run, cancel: cancel, done: make(chan struct{}), art: NewArtworkExport(dir), artDone: make(chan struct{})}
	for _, entry := range []struct {
		iface   string
		methods map[string]any
	}{
		{root, map[string]any{"Raise": s.Raise, "Quit": s.Quit}},
		{player, map[string]any{
			"Next": s.Next, "Previous": s.Previous, "Play": s.Play, "Pause": s.Pause,
			"PlayPause": s.PlayPause, "Stop": s.Stop, "Seek": s.SeekRelative, "SetPosition": s.SetPosition,
		}},
		{props, map[string]any{"Get": s.Get, "GetAll": s.GetAll, "Set": s.Set}},
		{"org.freedesktop.DBus.Introspectable", map[string]any{"Introspect": s.Introspect}},
	} {
		if err := conn.ExportMethodTable(entry.methods, path, entry.iface); err != nil {
			cancel()
			_ = s.art.close()
			_ = conn.Close()
			return nil, fmt.Errorf("mpris: export %s: %w", entry.iface, err)
		}
	}
	go s.publish()
	go s.publishArtwork()
	return s, nil
}

// Close cancels publishing and in-flight actions, closes ingress, then joins workers.
func (s *Server) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.cancel()
		s.mu.Unlock()
		// Closing the private connection releases the owned name without a DBus round trip.
		s.closeErr = s.conn.Close()
		<-s.done
		<-s.artDone
		s.actions.Wait()
		s.closeErr = errors.Join(s.closeErr, s.art.close())
	})
	return s.closeErr
}

func (s *Server) publish() {
	defer close(s.done)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	previous := s.properties(player)
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
			current := s.properties(player)
			changed := map[string]dbus.Variant{}
			for key, v := range current {
				if key == "Position" {
					continue
				} // Position advances naturally; Seeked is sent for discontinuities.
				if !reflect.DeepEqual(previous[key].Value(), v.Value()) {
					changed[key] = v
				}
			}
			if len(changed) > 0 {
				_ = s.conn.Emit(path, props+".PropertiesChanged", player, changed, []string{})
			}
			previous = current
		}
	}
}

func trackPath(t music.Track) dbus.ObjectPath {
	if t.URI == "" {
		return "/org/mpris/MediaPlayer2/TrackList/NoTrack"
	}
	sum := sha256.Sum256([]byte(t.URI))
	return dbus.ObjectPath("/org/mpris/MediaPlayer2/Track/" + hex.EncodeToString(sum[:16]))
}
func metadata(t music.Track) map[string]dbus.Variant {
	m := map[string]dbus.Variant{"mpris:trackid": dbus.MakeVariant(trackPath(t))}
	if t.URI == "" {
		return m
	}
	m["xesam:url"] = dbus.MakeVariant(t.URI)
	m["xesam:title"] = dbus.MakeVariant(t.Title)
	m["xesam:artist"] = dbus.MakeVariant([]string{t.Artist})
	m["xesam:album"] = dbus.MakeVariant(t.Album)
	if t.ImageURL != "" {
		m["mpris:artUrl"] = dbus.MakeVariant(t.ImageURL)
	}
	if t.DurationMS > 0 {
		m["mpris:length"] = dbus.MakeVariant(t.DurationMS * 1000)
	}
	return m
}
func (s *Server) properties(iface string) map[string]dbus.Variant {
	if iface == root {
		return map[string]dbus.Variant{
			"CanQuit": dbus.MakeVariant(false), "CanRaise": dbus.MakeVariant(false), "HasTrackList": dbus.MakeVariant(false),
			"Identity": dbus.MakeVariant("Zarlplayer"), "DesktopEntry": dbus.MakeVariant("zarlplayer"),
			"SupportedUriSchemes": dbus.MakeVariant([]string{}), "SupportedMimeTypes": dbus.MakeVariant([]string{}),
		}
	}
	if iface != player {
		return nil
	}
	p := s.service.Snapshot()
	hasTrack := p.Track.URI != ""
	status := "Stopped"
	if hasTrack {
		status = "Paused"
		if p.Playing {
			status = "Playing"
		}
	}
	meta := metadata(p.Track)
	if local := s.art.current(p); local != "" {
		meta["mpris:artUrl"] = dbus.MakeVariant(local)
	}
	return map[string]dbus.Variant{
		"PlaybackStatus": dbus.MakeVariant(status), "Metadata": dbus.MakeVariant(meta),
		"Position":    dbus.MakeVariant(max(int64(0), p.PositionMS) * 1000),
		"Volume":      dbus.MakeVariant(float64(max(0, min(100, p.Volume))) / 100),
		"MinimumRate": dbus.MakeVariant(float64(1)), "MaximumRate": dbus.MakeVariant(float64(1)), "Rate": dbus.MakeVariant(float64(1)),
		"CanGoNext": dbus.MakeVariant(p.Ready && hasTrack), "CanGoPrevious": dbus.MakeVariant(p.Ready && hasTrack),
		"CanPlay": dbus.MakeVariant(p.Ready && hasTrack), "CanPause": dbus.MakeVariant(p.Ready && hasTrack),
		"CanSeek": dbus.MakeVariant(p.Ready && hasTrack), "CanControl": dbus.MakeVariant(p.Ready),
	}
}
func invalid(msg string) *dbus.Error {
	return &dbus.Error{Name: "org.freedesktop.DBus.Error.InvalidArgs", Body: []any{msg}}
}
func unsupported() *dbus.Error {
	return &dbus.Error{Name: "org.freedesktop.DBus.Error.NotSupported", Body: []any{"not supported"}}
}
func (s *Server) action(kind string, value int64) *dbus.Error {
	s.mu.Lock()
	if s.closed || s.ctx.Err() != nil {
		s.mu.Unlock()
		return dbus.MakeFailedError(errors.New("player closing"))
	}
	s.actions.Add(1)
	s.mu.Unlock()
	defer s.actions.Done()
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
	defer cancel()
	if err := s.service.Action(ctx, music.Action{Kind: kind, Value: value}); err != nil {
		return dbus.MakeFailedError(err)
	}
	return nil
}
func (s *Server) Next() *dbus.Error {
	if s.service.Snapshot().Track.URI == "" {
		return invalid("no current track")
	}
	return s.action("next", 0)
}
func (s *Server) Previous() *dbus.Error {
	if s.service.Snapshot().Track.URI == "" {
		return invalid("no current track")
	}
	return s.action("previous", 0)
}
func (s *Server) Play() *dbus.Error {
	p := s.service.Snapshot()
	if p.Track.URI == "" {
		return invalid("no current track")
	}
	return s.action("resume", 0)
}
func (s *Server) Pause() *dbus.Error {
	return s.action("pause", 0)
}
func (s *Server) PlayPause() *dbus.Error {
	if s.service.Snapshot().Track.URI == "" {
		return invalid("no current track")
	}
	return s.action("toggle", 0)
}
func (s *Server) Stop() *dbus.Error { return s.Pause() }
func (s *Server) SeekRelative(offset int64) *dbus.Error {
	p := s.service.Snapshot()
	if p.Track.URI == "" {
		return invalid("no current track")
	}
	if offset/1000 > math.MaxInt64-p.PositionMS || offset/1000 < -p.PositionMS {
		return invalid("seek outside track")
	}
	pos := p.PositionMS + offset/1000
	if pos < 0 || (p.Track.DurationMS > 0 && pos > p.Track.DurationMS) {
		return invalid("seek outside track")
	}
	if err := s.action("seek", pos); err != nil {
		return err
	}
	_ = s.conn.Emit(path, player+".Seeked", pos*1000)
	return nil
}
func (s *Server) SetPosition(id dbus.ObjectPath, position int64) *dbus.Error {
	p := s.service.Snapshot()
	if p.Track.URI == "" || id != trackPath(p.Track) {
		return invalid("track mismatch")
	}
	if position < 0 || (p.Track.DurationMS > 0 && position/1000 > p.Track.DurationMS) {
		return invalid("position outside track")
	}
	pos := position / 1000
	if err := s.action("seek", pos); err != nil {
		return err
	}
	_ = s.conn.Emit(path, player+".Seeked", pos*1000)
	return nil
}
func (s *Server) Raise() *dbus.Error { return unsupported() }
func (s *Server) Quit() *dbus.Error  { return unsupported() }
func (s *Server) Get(iface, property string) (dbus.Variant, *dbus.Error) {
	m := s.properties(iface)
	if m == nil {
		return dbus.Variant{}, invalid("unknown interface")
	}
	v, ok := m[property]
	if !ok {
		return dbus.Variant{}, invalid("unknown property")
	}
	return v, nil
}
func (s *Server) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	m := s.properties(iface)
	if m == nil {
		return nil, invalid("unknown interface")
	}
	return m, nil
}
func (s *Server) Set(iface, property string, value dbus.Variant) *dbus.Error {
	if iface != player || property != "Volume" {
		return unsupported()
	}
	v, ok := value.Value().(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return invalid("volume must be between 0 and 1")
	}
	return s.action("volume", int64(math.Round(v*100)))
}
func (s *Server) Introspect() (string, *dbus.Error) { return introspection, nil }
