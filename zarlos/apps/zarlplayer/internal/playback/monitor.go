package playback

import (
	"context"

	librespot "github.com/devgianlu/go-librespot"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// PlaybackMonitor owns the PCM analysis worker for one connected playback session.
// The player must stop reading wrapped sources before Close joins the worker.
type PlaybackMonitor struct {
	analysis *Spectrum
}

// NewPlaybackMonitor starts a worker owned by the returned monitor.
func NewPlaybackMonitor(ctx context.Context) *PlaybackMonitor {
	return &PlaybackMonitor{analysis: NewSpectrum(ctx)}
}

// Wrap passes PCM through to the player while collecting analysis.
// The player owns and closes the returned source.
func (m *PlaybackMonitor) Wrap(source librespot.AudioSource, rate, channels int) librespot.AudioSource {
	return m.analysis.Wrap(source, rate, channels)
}

// Reset discards analysis from the previous playback position or state.
func (m *PlaybackMonitor) Reset() { m.analysis.Reset() }

// Snapshot detaches track, queue and fresh spectrum data from the session state.
// A nil monitor represents an unconnected engine and has no analysis resources.
func (m *PlaybackMonitor) Snapshot(state music.Playback) music.Playback {
	state.Track = music.CloneTrack(state.Track)
	state.Queue = music.CloneTracks(state.Queue)
	state.Spectrum = nil
	if m != nil && state.Ready && state.Playing && state.Error == "" {
		state.Spectrum = m.analysis.SnapshotAt(state.PositionMS)
	}
	return state
}

// Close stops and joins the analysis worker; it is idempotent.
func (m *PlaybackMonitor) Close() { m.analysis.Close() }
