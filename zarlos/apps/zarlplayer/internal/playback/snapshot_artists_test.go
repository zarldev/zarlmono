package playback_test

import (
	"io"
	"math"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

func TestSnapshotDetachesArtistCredits(t *testing.T) {
	e := playback.New(t.TempDir())
	state := music.Playback{
		Track: music.Track{URI: "playing", Artists: []music.Artist{{Name: "original"}}},
		Queue: []music.Track{{URI: "queued", Artists: []music.Artist{{Name: "queued artist"}}}},
	}
	got := e.Snapshot()
	if got.Ready || len(got.Spectrum) != 0 {
		t.Fatalf("zero-connection engine has active playback: %+v", got)
	}
	// Exercise the same snapshot owner as Engine without opening a Spotify session.
	monitor := playback.NewPlaybackMonitor(t.Context())
	t.Cleanup(monitor.Close)
	got = monitor.Snapshot(state)
	got.Track.Artists[0].Name = "changed"
	got.Queue[0].Artists[0].Name = "changed"
	again := monitor.Snapshot(state)
	if again.Track.Artists[0].Name != "original" || again.Queue[0].Artists[0].Name != "queued artist" {
		t.Fatal("snapshot aliases artist credits")
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestEngineSpectrumSnapshotAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		monitor := playback.NewPlaybackMonitor(t.Context())
		t.Cleanup(monitor.Close)
		const rate = 44100
		const samples = 2048
		pcm := make([]float32, samples)
		for i := range pcm {
			pcm[i] = float32(0.8 * math.Sin(2*math.Pi*440*float64(i)/rate))
		}
		source := monitor.Wrap(&spectrumFake{data: pcm}, rate, 1)
		defer func() { _ = source.(io.Closer).Close() }()
		feed(t, source, samples)
		state := music.Playback{Ready: true, Playing: true, PositionMS: 23}
		got := monitor.Snapshot(state)
		if len(got.Spectrum) != spectrumBands || slices.Max(got.Spectrum) < .6 {
			t.Fatalf("real PCM analysis not exposed: %v", got.Spectrum)
		}
		original := slices.Clone(got.Spectrum)
		got.Spectrum[0] = 999
		if !slices.Equal(monitor.Snapshot(state).Spectrum, original) {
			t.Fatal("spectrum snapshot aliases worker data")
		}
		for _, inactive := range []music.Playback{
			{Ready: true, PositionMS: 23},
			{Playing: true, PositionMS: 23},
			{Ready: true, Playing: true, Error: "audio output stopped", PositionMS: 23},
		} {
			if bars := monitor.Snapshot(inactive).Spectrum; len(bars) != 0 {
				t.Fatalf("inactive playback displays stale analysis: %v", bars)
			}
		}
		monitor.Close() // Close joins the analysis worker before returning.
		if bars := monitor.Snapshot(state).Spectrum; len(bars) != 0 {
			t.Fatalf("closed worker exposes spectrum: %v", bars)
		}
		monitor.Close()
	})
}
