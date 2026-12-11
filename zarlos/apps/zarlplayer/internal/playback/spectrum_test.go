package playback_test

import (
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

const (
	spectrumWindow = 2048
	spectrumBands  = 28
)

type spectrumFake struct {
	mu      sync.Mutex
	data    []float32
	pos     int64
	reads   int
	closed  int
	err     error
	entered chan struct{}
	release chan struct{}
}

func (f *spectrumFake) Read(p []float32) (int, error) {
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
		<-f.release
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	n := copy(p, f.data)
	f.data = f.data[n:]
	if len(f.data) == 0 {
		return n, f.err
	}
	return n, nil
}
func (f *spectrumFake) SetPositionMs(pos int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pos = pos
	return f.err
}
func (f *spectrumFake) PositionMs() int64 { f.mu.Lock(); defer f.mu.Unlock(); return f.pos }
func (f *spectrumFake) Close() error      { f.mu.Lock(); defer f.mu.Unlock(); f.closed++; return f.err }

func tone(freq float64, channels int, anti bool) []float32 {
	data := make([]float32, spectrumWindow*channels)
	for i := range spectrumWindow {
		v := float32(0.8 * math.Sin(2*math.Pi*freq*float64(i)/44100))
		for ch := range channels {
			data[i*channels+ch] = v
			if anti && ch == 1 {
				data[i*channels+ch] = -v
			}
		}
	}
	return data
}
func feed(t *testing.T, s interface{ Read([]float32) (int, error) }, count int) []float32 {
	t.Helper()
	buf := make([]float32, count)
	if n, err := s.Read(buf); n != count || (err != nil && !errors.Is(err, io.EOF)) {
		t.Fatalf("read: %d/%d %v", n, count, err)
	}
	synctest.Wait()
	return buf
}

func requireBars(t *testing.T, a *playback.Spectrum) []float64 {
	t.Helper()
	synctest.Wait()
	bars := a.Snapshot()
	if len(bars) != spectrumBands {
		t.Fatalf("no spectrum result: %v", bars)
	}
	return bars
}

func assertPeak(t *testing.T, bars []float64, freq float64) {
	t.Helper()
	band := int(math.Log(freq/40) / math.Log(400) * spectrumBands)
	peak := slices.Index(bars, slices.Max(bars))
	if math.Abs(float64(peak-band)) > 1 || bars[band] < .6 {
		t.Fatalf("%v Hz: peak %d want %d: %v", freq, peak, band, bars)
	}
}

func TestSpectrumTonesAndSilence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		for _, freq := range []float64{110, 1000, 8000} {
			data := tone(freq, 2, true)
			f := &spectrumFake{data: slices.Clone(data), err: io.EOF}
			s := a.Wrap(f, 44100, 2)
			if got := feed(t, s, len(data)); !slices.Equal(got, data) {
				t.Fatal("audio modified")
			}
			assertPeak(t, requireBars(t, a), freq)
		}
		s := a.Wrap(&spectrumFake{data: make([]float32, spectrumWindow*2)}, 44100, 2)
		feed(t, s, spectrumWindow*2)
		if slices.Max(requireBars(t, a)) != 0 {
			t.Fatal("silence produced bars")
		}
	})
}

func TestSpectrumPassthroughSeekCloseAndSnapshots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		want := tone(440, 2, false)
		f := &spectrumFake{data: slices.Clone(want), err: io.EOF}
		s := a.Wrap(f, 0, 2)
		got := make([]float32, len(want))
		for off := 0; off < len(got); {
			end := min(len(got), off+53)
			n, err := s.Read(got[off:end])
			off += n
			if off == len(got) && !errors.Is(err, io.EOF) {
				t.Fatalf("partial EOF: %v", err)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatal("audio modified")
		}
		bars := requireBars(t, a)
		bars[0] = 999
		if a.Snapshot()[0] == 999 {
			t.Fatal("snapshot shared")
		}
		if err := s.SetPositionMs(123); !errors.Is(err, io.EOF) || s.PositionMs() != 123 {
			t.Fatalf("seek: %v %d", err, s.PositionMs())
		}
		if a.Snapshot() != nil {
			t.Fatal("seek did not reset")
		}
		closer := s.(io.Closer)
		if err := closer.Close(); !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		_ = closer.Close()
		if f.closed != 1 {
			t.Fatalf("close forwarded %d times", f.closed)
		}
		feed(t, a.Wrap(&spectrumFake{data: tone(440, 2, false)}, 44100, 2), spectrumWindow*2)
		_ = requireBars(t, a)
		time.Sleep(351 * time.Millisecond)
		if a.Snapshot() != nil {
			t.Fatal("stale result")
		}
	})
}

func TestSpectrumResetRejectsInflightAndConcurrentClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		f := &spectrumFake{data: tone(1000, 2, false), entered: make(chan struct{}, 1), release: make(chan struct{})}
		s := a.Wrap(f, 44100, 2)
		done := make(chan struct{})
		go func() { defer close(done); _, _ = s.Read(make([]float32, spectrumWindow*2)) }()
		<-f.entered
		a.Reset()
		close(f.release)
		<-done
		synctest.Wait()
		if a.Snapshot() != nil {
			t.Fatal("old in-flight read published")
		}
		f.mu.Lock()
		f.data = tone(2000, 2, false)
		f.mu.Unlock()
		feed(t, s, spectrumWindow*2)
		if slices.Max(requireBars(t, a)) == 0 {
			t.Fatal("reset disabled active source")
		}
		old := s
		s = a.Wrap(&spectrumFake{data: tone(1000, 2, false)}, 44100, 2)
		f.mu.Lock()
		f.data = tone(1000, 2, false)
		f.mu.Unlock()
		feed(t, old, spectrumWindow*2)
		if a.Snapshot() != nil {
			t.Fatal("old source survived wrap")
		}
		feed(t, s, spectrumWindow*2)
		_ = requireBars(t, a)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for range 30 {
					_ = a.Snapshot()
					a.Reset()
					_, _ = s.Read(make([]float32, 17))
				}
			})
		}
		a.Close()
		wg.Wait()
		a.Close()
		if a.Snapshot() != nil || a.SnapshotAt(23) != nil {
			t.Fatal("close retained bars")
		}
	})
}

func TestSpectrumInvalidInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		for _, data := range [][]float32{make([]float32, spectrumWindow), func() []float32 {
			v := make([]float32, spectrumWindow)
			for i := range v {
				v[i] = float32(math.NaN())
			}
			return v
		}()} {
			feed(t, a.Wrap(&spectrumFake{data: data}, 44100, 1), len(data))
			if slices.Max(requireBars(t, a)) != 0 {
				t.Fatal("invalid input produced bars")
			}
		}
		// An absent decoder rate falls back to 44100 rather than dividing by zero.
		feed(t, a.Wrap(&spectrumFake{data: tone(100, 1, false)}, 0, 1), spectrumWindow)
		assertPeak(t, requireBars(t, a), 100)
	})
}

// Broadband energy must not leave a permanent hole in a sub-bin-width log band.
func TestSpectrumBroadbandSubBinBands(t *testing.T) {
	for _, rate := range []int{44100, 48000, 96000} {
		t.Run(strconv.Itoa(rate), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := playback.NewSpectrum(t.Context())
				defer a.Close()
				samples := make([]float32, spectrumWindow)
				var state uint32 = 1
				for i := range samples {
					state = state*1664525 + 1013904223
					samples[i] = float32(float64(state)/float64(^uint32(0))*1.6 - 0.8)
				}
				feed(t, a.Wrap(&spectrumFake{data: samples}, rate, 1), len(samples))
				bars := requireBars(t, a)
				if bars[1] <= 0 {
					t.Fatalf("band 1 blank at %d Hz: %v", rate, bars)
				}
				for band, level := range bars {
					if level <= 0 || level > 1 || math.IsNaN(level) {
						t.Fatalf("band %d at %d Hz: %v", band, rate, bars)
					}
				}
				for i := range samples {
					samples[i] = float32(0.8 * math.Sin(2*math.Pi*55*float64(i)/float64(rate)))
				}
				feed(t, a.Wrap(&spectrumFake{data: samples}, rate, 1), len(samples))
				if low := requireBars(t, a); low[1] <= 0 {
					t.Fatalf("55 Hz left band 1 blank: %v", low)
				}
				feed(t, a.Wrap(&spectrumFake{data: make([]float32, spectrumWindow)}, rate, 1), spectrumWindow)
				if slices.Max(requireBars(t, a)) != 0 {
					t.Fatal("silence produced bars")
				}
			})
		})
	}
}

func TestSpectrumQueuedGenerationAndConcurrentAccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		s := a.Wrap(&spectrumFake{data: tone(300, 2, false)}, 44100, 2)
		feed(t, s, spectrumWindow*2)
		_ = requireBars(t, a)
		a.Reset()
		if a.Snapshot() != nil || a.SnapshotAt(23) != nil {
			t.Fatal("old generation published")
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for range 30 {
					_ = a.Snapshot()
					_ = a.SnapshotAt(23)
					a.Reset()
					_, _ = s.Read(make([]float32, 17))
				}
			})
		}
		a.Close()
		wg.Wait()
		if a.Snapshot() != nil {
			t.Fatal("closed analyser published")
		}
	})
}

func TestSpectrumStereoChannels(t *testing.T) {
	for _, tc := range []struct {
		name        string
		left, right float32
	}{
		{"left only", .8, 0}, {"right only", 0, .8}, {"anti phase", .8, -.8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := playback.NewSpectrum(t.Context())
				defer a.Close()
				data := make([]float32, spectrumWindow*2)
				for i := range spectrumWindow {
					v := float32(math.Sin(2 * math.Pi * 1000 * float64(i) / 44100))
					data[2*i], data[2*i+1] = tc.left*v, tc.right*v
				}
				got := feed(t, a.Wrap(&spectrumFake{data: slices.Clone(data)}, 44100, 2), len(data))
				if !slices.Equal(got, data) {
					t.Fatal("audio modified")
				}
				assertPeak(t, requireBars(t, a), 1000)
			})
		})
	}
}

func TestSpectrumDistinctStereoBands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		data := make([]float32, spectrumWindow*2)
		for i := range spectrumWindow {
			data[2*i] = float32(.8 * math.Sin(2*math.Pi*110*float64(i)/44100))
			data[2*i+1] = float32(.8 * math.Sin(2*math.Pi*8000*float64(i)/44100))
		}
		feed(t, a.Wrap(&spectrumFake{data: data}, 44100, 2), len(data))
		bars := requireBars(t, a)
		for _, freq := range []float64{110, 8000} {
			band := int(math.Log(freq/40) / math.Log(400) * spectrumBands)
			if bars[band] < .6 {
				t.Fatalf("missing %v Hz channel in band %d: %v", freq, band, bars)
			}
		}
	})
}

func TestSpectrumPartialInterleavedWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		data := tone(1000, 2, false)
		for i := range spectrumWindow {
			data[2*i] = 0
		}
		f := &spectrumFake{data: slices.Clone(data)}
		s := a.Wrap(f, 44100, 2)
		got := make([]float32, len(data))
		for off := 0; off < len(data)-1; {
			end := min(off+53, len(data)-1)
			n, err := s.Read(got[off:end])
			if n != end-off || err != nil {
				t.Fatalf("partial read: %d %v", n, err)
			}
			off = end
		}
		synctest.Wait()
		if a.Snapshot() != nil {
			t.Fatal("incomplete stereo window published")
		}
		if n, err := s.Read(got[len(data)-1:]); n != 1 || err != nil || !slices.Equal(got, data) {
			t.Fatalf("last sample: %d %v", n, err)
		}
		if slices.Max(requireBars(t, a)) < .6 {
			t.Fatal("right-only window not analysed")
		}
		f.mu.Lock()
		f.data = data[:55]
		f.mu.Unlock()
		feed(t, s, 55)
		a.Reset()
		if a.Snapshot() != nil {
			t.Fatal("reset retained bars")
		}
		f.mu.Lock()
		f.data = slices.Clone(data)
		f.mu.Unlock()
		feed(t, s, len(data)-55)
		if a.Snapshot() != nil {
			t.Fatal("reset retained partial channel")
		}
		feed(t, s, 55)
		_ = requireBars(t, a)
		f.mu.Lock()
		f.data = data[:55]
		f.mu.Unlock()
		feed(t, s, 55)
		if err := s.SetPositionMs(0); err != nil {
			t.Fatal(err)
		}
		if a.Snapshot() != nil {
			t.Fatal("seek retained bars")
		}
		f.mu.Lock()
		f.data = slices.Clone(data)
		f.mu.Unlock()
		feed(t, s, len(data)-55)
		if a.Snapshot() != nil {
			t.Fatal("seek retained partial channel")
		}
	})
}

func TestSpectrumOverlappingStereoFramesOwnSamples(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		const hop = spectrumWindow / 2
		data := make([]float32, (spectrumWindow+2*hop)*2)
		for i := range len(data) / 2 {
			freq := 110.0
			if i >= hop {
				freq = 1000
			}
			if i >= 2*hop {
				freq = 8000
			}
			v := float32(.8 * math.Sin(2*math.Pi*freq*float64(i)/44100))
			data[2*i], data[2*i+1] = v, -v
		}
		s := a.Wrap(&spectrumFake{data: slices.Clone(data)}, 44100, 2)
		for _, count := range []int{spectrumWindow * 2, hop * 2, hop * 2} {
			feed(t, s, count)
		}
		for _, tc := range []struct {
			ms   int64
			freq float64
		}{{23, 110}, {46, 1000}, {69, 8000}} {
			bars := a.SnapshotAt(tc.ms)
			if len(bars) != spectrumBands {
				t.Fatalf("missing overlapping frame at %dms", tc.ms)
			}
			assertPeak(t, bars, tc.freq)
		}
	})
}

func TestSpectrumBufferedPlaybackClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		const rate = 44100
		data := make([]float32, 3*rate*2)
		for i := range 2 * rate {
			freq := 110.0
			if i >= rate {
				freq = 8000
			}
			v := float32(.8 * math.Sin(2*math.Pi*freq*float64(i)/rate))
			data[2*i], data[2*i+1] = v, v
		}
		s := a.Wrap(&spectrumFake{data: data, pos: 9000}, rate, 2)
		// Allow the bounded DSP queue to drain as the decoder reads ahead.
		for remaining := len(data); remaining > 0; {
			count := min(remaining, spectrumWindow*2)
			feed(t, s, count)
			remaining -= count
		}
		for _, tc := range []struct {
			pos  int64
			freq float64
		}{{500, 110}, {1500, 8000}} {
			bars := a.SnapshotAt(tc.pos)
			if len(bars) != spectrumBands {
				t.Fatalf("missing %v Hz at %dms", tc.freq, tc.pos)
			}
			assertPeak(t, bars, tc.freq)
			band := int(math.Log(tc.freq/40) / math.Log(400) * spectrumBands)
			bars[band] = 999
			if a.SnapshotAt(tc.pos)[band] == 999 {
				t.Fatal("timed snapshot aliases history")
			}
		}
		if bars := a.SnapshotAt(2500); len(bars) == 0 || slices.Max(bars) != 0 {
			t.Fatalf("buffered silence not displayed: %v", bars)
		}
		if a.SnapshotAt(0) != nil || a.SnapshotAt(3500) != nil {
			t.Fatal("future or expired frame")
		}
		time.Sleep(time.Hour)
		if len(a.SnapshotAt(500)) == 0 {
			t.Fatal("buffered frame expired before playback")
		}
		a.Reset()
		if a.SnapshotAt(500) != nil {
			t.Fatal("reset retained buffered history")
		}
	})
}

func TestSpectrumSampleClockPartialReadsAndSeek(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		f := &spectrumFake{data: make([]float32, 44100*2), pos: 9000}
		s := a.Wrap(f, 44100, 2)
		buf := make([]float32, 53)
		for total := 0; total < 44100*2; {
			n, _ := s.Read(buf)
			total += n
			if got, want := s.PositionMs(), int64(total)*1000/2/44100; got != want {
				t.Fatalf("clock at sample %d: got %d want %d", total, got, want)
			}
		}
		if err := s.SetPositionMs(5000); err != nil || s.PositionMs() != 5000 {
			t.Fatalf("seek clock: %d %v", s.PositionMs(), err)
		}
		f.mu.Lock()
		f.data = make([]float32, spectrumWindow*2)
		f.mu.Unlock()
		feed(t, s, spectrumWindow*2)
		if bars := a.SnapshotAt(5023); len(bars) != spectrumBands {
			t.Fatalf("missing post-seek frame: %v", bars)
		}
		if a.SnapshotAt(5022) != nil {
			t.Fatal("post-seek frame preceded centre")
		}
		before := s.PositionMs()
		a.Reset()
		if s.PositionMs() != before {
			t.Fatal("reset rewound sample clock")
		}
	})
}

func TestSpectrumHistoryBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		// More than 256 overlapping windows; the oldest history must be evicted.
		const hop = spectrumWindow / 2
		data := tone(440, 1, false)
		f := &spectrumFake{data: slices.Clone(data)}
		s := a.Wrap(f, 44100, 1)
		feed(t, s, len(data))
		if a.SnapshotAt(23) == nil {
			t.Fatal("first frame missing")
		}
		for range 270 {
			f.mu.Lock()
			f.data = slices.Clone(data[:hop])
			f.mu.Unlock()
			feed(t, s, hop)
		}
		if a.SnapshotAt(23) != nil {
			t.Fatal("oldest frame was not evicted")
		}
		if a.SnapshotAt(s.PositionMs()-24) == nil {
			t.Fatal("newest frame was lost")
		}
	})
}

func TestSpectrumClockAdvancesBetweenOutputRefills(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := playback.NewSpectrum(t.Context())
		defer a.Close()
		const rate = 44100
		data := make([]float32, rate*2)
		for i := range data {
			freq := 110.0
			if i >= rate/10 {
				freq = 1000
			}
			if i >= rate/5 {
				freq = 8000
			}
			data[i] = float32(.8 * math.Sin(2*math.Pi*freq*float64(i)/rate))
		}
		s := a.Wrap(&spectrumFake{data: data}, rate, 1)
		for remaining := len(data); remaining > 0; {
			count := min(remaining, spectrumWindow)
			feed(t, s, count)
			remaining -= count
		}
		if a.SnapshotAt(0) != nil {
			t.Fatal("future frame visible")
		}
		assertPeak(t, a.SnapshotAt(23), 110)
		time.Sleep(150 * time.Millisecond)
		assertPeak(t, a.SnapshotAt(23), 1000)
		assertPeak(t, a.SnapshotAt(223), 8000)
		time.Sleep(3 * time.Second)
		if a.SnapshotAt(223) != nil {
			t.Fatal("stalled output held stale frame")
		}
	})
}
