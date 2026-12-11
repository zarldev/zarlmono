package playback

import (
	"context"
	"io"
	"math"
	"math/cmplx"
	"sync"
	"time"

	librespot "github.com/devgianlu/go-librespot"
)

const (
	spectrumWindow = 2048
	spectrumHop    = spectrumWindow / 2
	spectrumBands  = 28
	spectrumAge    = 350 * time.Millisecond
	// Cover several seconds of output read-ahead without unbounded DSP work.
	spectrumHistory = 256
)

type spectrumFrame struct {
	samples    []float32
	right      []float32
	rate       int
	gen        uint64
	owner      *spectrumSource
	at         time.Time
	positionMS int64
}

type spectrumResult struct {
	bars       []float64
	positionMS int64
}

// Spectrum owns asynchronous PCM analysis but not the underlying audio sources.
// Close it after the player has stopped reading its wrapped sources.
type Spectrum struct {
	mu      sync.Mutex
	gen     uint64
	active  *spectrumSource
	bars    []float64
	history []spectrumResult
	at      time.Time
	clockAt time.Time
	clockMS int64
	closed  bool
	frames  chan spectrumFrame
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewSpectrum starts an analysis worker owned and joined by Spectrum.Close.
func NewSpectrum(ctx context.Context) *Spectrum {
	ctx, cancel := context.WithCancel(ctx)
	a := &Spectrum{frames: make(chan spectrumFrame, spectrumHistory), cancel: cancel, done: make(chan struct{})}
	go a.run(ctx)
	return a
}

func (a *Spectrum) run(ctx context.Context) {
	defer close(a.done)
	for {
		select {
		case <-ctx.Done():
			return
		case frame := <-a.frames:
			bars := spectrumFFT(frame.samples, frame.rate)
			if len(frame.right) == spectrumWindow {
				right := spectrumFFT(frame.right, frame.rate)
				for i := range bars {
					bars[i] = max(bars[i], right[i])
				}
			}
			a.mu.Lock()
			if !a.closed && ctx.Err() == nil && frame.gen == a.gen && frame.owner == a.active && time.Since(frame.at) < spectrumAge {
				a.bars, a.at = bars, frame.at
				if len(a.history) == spectrumHistory {
					copy(a.history, a.history[1:])
					a.history = a.history[:spectrumHistory-1]
				}
				a.history = append(a.history, spectrumResult{bars: bars, positionMS: frame.positionMS})
			}
			a.mu.Unlock()
		}
	}
}

// Reset discards displayed and queued analysis, including partial windows,
// without changing the wrapped source's playback sample clock.
func (a *Spectrum) Reset() {
	a.mu.Lock()
	a.gen++
	gen, active := a.gen, a.active
	a.bars, a.at = nil, time.Time{}
	a.history = nil
	a.clockAt = time.Time{}
	a.mu.Unlock()
	// Never take the source mutex while holding a.mu: Read takes them in
	// the opposite order. A newer read may already have started a new window.
	if active != nil {
		active.mu.Lock()
		if active.gen < gen {
			active.window, active.right, active.phase, active.gen = nil, nil, 0, gen
		}
		active.mu.Unlock()
	}
}

// Snapshot returns independent current levels, or nil when no fresh frame exists.
func (a *Spectrum) Snapshot() []float64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.at.IsZero() || time.Since(a.at) >= spectrumAge {
		return nil
	}
	return append([]float64(nil), a.bars...)
}

// SnapshotAt returns independent levels at the player's output-delay-adjusted
// position; buffered frames remain available until played or expired.
func (a *Spectrum) SnapshotAt(positionMS int64) []float64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshotAtTime(positionMS, time.Now())
}

// The PulseAudio backend reports buffered position only at refill boundaries.
// Advance between those boundaries instead of freezing the bars until a refill.
// Caller holds a.mu; an explicit time keeps the presentation clock testable.
func (a *Spectrum) snapshotAtTime(positionMS int64, now time.Time) []float64 {
	if a.clockAt.IsZero() || a.clockMS != positionMS {
		a.clockMS, a.clockAt = positionMS, now
	}
	positionMS += now.Sub(a.clockAt).Milliseconds()
	if a.closed {
		return nil
	}
	for i := len(a.history) - 1; i >= 0; i-- {
		frame := a.history[i]
		if frame.positionMS <= positionMS {
			if positionMS-frame.positionMS >= spectrumAge.Milliseconds() {
				return nil
			}
			return append([]float64(nil), frame.bars...)
		}
	}
	return nil
}

// Close invalidates results and stops and joins the analysis worker; it is idempotent.
func (a *Spectrum) Close() {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		a.gen++
		a.bars = nil
		a.history = nil
		a.cancel()
	}
	a.mu.Unlock()
	<-a.done
}

// Wrap starts a new source generation and returns a PCM passthrough with a
// sample-based playback clock. rate is the decoded sample rate (44100 is used
// when unavailable); channels is the number of interleaved channels.
// The caller owns and closes the returned source separately from Spectrum.
func (a *Spectrum) Wrap(source librespot.AudioSource, rate, channels int) librespot.AudioSource {
	if rate <= 0 || rate > 384000 {
		rate = 44100
	}
	a.mu.Lock()
	a.gen++
	a.bars, a.at = nil, time.Time{}
	a.history = nil
	a.clockAt = time.Time{}
	s := &spectrumSource{source: source, analyser: a, rate: rate, channels: channels, gen: a.gen}
	a.active = s
	a.mu.Unlock()
	return s
}

func (a *Spectrum) submit(frame spectrumFrame) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || frame.gen != a.gen || frame.owner != a.active {
		return
	}
	select {
	case a.frames <- frame:
	default:
		// Bound overload by dropping the oldest work; never block audio on DSP.
		select {
		case <-a.frames:
		default:
		}
		select {
		case a.frames <- frame:
		default:
		}
	}
}

type spectrumSource struct {
	source    librespot.AudioSource
	analyser  *Spectrum
	rate      int
	channels  int
	gen       uint64
	mu        sync.Mutex // protects the sample clock, phase, and partial windows
	window    []float32
	right     []float32
	phase     int
	baseMS    int64
	samples   int64 // interleaved samples returned since wrap or seek
	closed    bool
	closeOnce sync.Once
	closeErr  error
}

func (s *spectrumSource) Read(dst []float32) (int, error) {
	// Never hold the collection or DSP mutex across the underlying audio read.
	s.analyser.mu.Lock()
	gen := s.analyser.gen
	s.analyser.mu.Unlock()
	n, err := s.source.Read(dst)
	if n <= 0 || s.channels <= 0 {
		return n, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	start := s.samples
	s.samples += int64(min(n, len(dst)))
	if s.closed {
		return n, err
	}
	// A reset discards partial windows, but subsequent audio on the same
	// source (e.g. resume after pause) can build fresh windows.
	s.analyser.mu.Lock()
	current, active := s.analyser.gen, s.analyser.active == s && !s.analyser.closed
	s.analyser.mu.Unlock()
	if !active || gen != current {
		return n, err
	}
	if s.gen != gen {
		s.window, s.right, s.phase, s.gen = nil, nil, 0, gen
	}
	limit := min(n, len(dst))
	for i, sample := range dst[:limit] {
		// Keep the interleaving phase across partial reads. Transform each
		// channel separately so opposing waveforms cannot cancel or distort.
		switch s.phase {
		case 0:
			s.window = append(s.window, sample)
		case 1:
			s.right = append(s.right, sample)
		}
		s.phase++
		if s.phase == s.channels {
			s.phase = 0
			if len(s.window) == spectrumWindow && (s.channels == 1 || len(s.right) == spectrumWindow) {
				// The queued frame owns these full windows. Copy the trailing
				// half into new buffers before collecting the next hop; the
				// worker may still be reading either channel of this frame.
				left, right := s.window, s.right
				centre := s.baseMS + (start+int64(i+1))*1000/int64(s.channels)/int64(s.rate) - int64(spectrumWindow/2)*1000/int64(s.rate)
				frame := spectrumFrame{samples: left, right: right, rate: s.rate, gen: gen, owner: s, at: time.Now(), positionMS: centre}
				s.window = append([]float32(nil), left[spectrumHop:]...)
				if s.channels != 1 {
					s.right = append([]float32(nil), right[spectrumHop:]...)
				} else {
					s.right = nil
				}
				s.analyser.submit(frame)
			}
		}
	}
	return n, err
}

func (s *spectrumSource) SetPositionMs(pos int64) error {
	// Invalidate in-flight reads even when the seek fails; the source decides
	// whether the position actually changes and its error passes through.
	s.analyser.Reset()
	s.mu.Lock()
	s.window, s.right = nil, nil
	s.phase = 0
	s.analyser.mu.Lock()
	s.gen = s.analyser.gen
	s.analyser.mu.Unlock()
	s.mu.Unlock()
	err := s.source.SetPositionMs(pos)
	s.mu.Lock()
	s.baseMS, s.samples = pos, 0
	if err != nil {
		s.baseMS = s.source.PositionMs()
	}
	s.mu.Unlock()
	return err
}

// PositionMs uses returned samples: decoder positions can jump by an entire
// compressed page. The player subtracts output buffering from this clock.
func (s *spectrumSource) PositionMs() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.channels <= 0 {
		return s.baseMS
	}
	return s.baseMS + s.samples*1000/int64(s.channels)/int64(s.rate)
}

func (s *spectrumSource) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.window, s.right = nil, nil
		s.mu.Unlock()
		if closer, ok := s.source.(io.Closer); ok {
			s.closeErr = closer.Close()
		}
	})
	return s.closeErr
}

// spectrumFFT returns actual Hann-windowed peak levels in log-spaced bands.
// A full-scale bin-centred sine is near 1; -75 dBFS and below is zero.
func spectrumFFT(samples []float32, rate int) []float64 {
	bars := make([]float64, spectrumBands)
	if len(samples) != spectrumWindow || rate <= 0 {
		return bars
	}
	fft := make([]complex128, spectrumWindow)
	var sum float64
	for i, v := range samples {
		window := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(spectrumWindow-1))
		sum += window
		if !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) {
			fft[i] = complex(float64(v)*window, 0)
		}
	}
	for i, j := 1, 0; i < spectrumWindow; i++ {
		bit := spectrumWindow >> 1
		for j&bit != 0 {
			j ^= bit
			bit >>= 1
		}
		j ^= bit
		if i < j {
			fft[i], fft[j] = fft[j], fft[i]
		}
	}
	for size := 2; size <= spectrumWindow; size <<= 1 {
		for start := 0; start < spectrumWindow; start += size {
			for k := range size / 2 {
				angle := -2 * math.Pi * float64(k) / float64(size)
				w := complex(math.Cos(angle), math.Sin(angle))
				u, v := fft[start+k], fft[start+k+size/2]*w
				fft[start+k], fft[start+k+size/2] = u+v, u-v
			}
		}
	}
	// Retain peak levels for bands containing measured bins. For bands narrower
	// than the FFT resolution with no bin, estimate energy at their log centre
	// from the adjacent measured magnitudes, before applying the dB scale.
	magnitudes := make([]float64, spectrumWindow/2+1)
	magnitudes[0] = cmplx.Abs(fft[0]) / sum // DC is not a doubled one-sided bin
	for k := 1; k < len(magnitudes); k++ {
		magnitudes[k] = 2 * cmplx.Abs(fft[k]) / sum
	}
	occupied := make([]bool, spectrumBands)
	level := func(amplitude float64) float64 {
		if amplitude <= 0 {
			return 0
		}
		return math.Max(0, math.Min(1, (20*math.Log10(amplitude)+75)/75))
	}
	for k := 1; k < len(magnitudes); k++ {
		freq := float64(k*rate) / spectrumWindow
		if freq < 40 || freq >= 16000 {
			continue
		}
		band := int(math.Log(freq/40) / math.Log(16000.0/40) * spectrumBands)
		if band < 0 || band >= spectrumBands {
			continue
		}
		occupied[band] = true
		bars[band] = max(bars[band], level(magnitudes[k]))
	}
	for band := range bars {
		if occupied[band] {
			continue
		}
		centre := 40 * math.Pow(16000.0/40, (float64(band)+0.5)/spectrumBands)
		position := centre * spectrumWindow / float64(rate)
		lo := int(position)
		if lo < 0 || lo+1 >= len(magnitudes) {
			continue
		}
		fraction := position - float64(lo)
		bars[band] = level(magnitudes[lo]*(1-fraction) + magnitudes[lo+1]*fraction)
	}
	return bars
}
