package playback_test

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/jfreymuth/pulse"
	"github.com/jfreymuth/pulse/proto"
)

const pulseTestTimeout = 2 * time.Second

// A read is a borrowed-buffer operation. Tests hold its reply to establish an
// exact Stop/restart boundary, and release every borrow before joining Done.
type pulseRead struct {
	size  int
	reply chan pulseReadResult
}

type pulseReadResult struct {
	n     int
	err   error
	value byte
}

type pulseReader struct {
	calls chan pulseRead
	done  chan struct{}
	once  sync.Once
}

func newPulseReader() *pulseReader {
	return &pulseReader{calls: make(chan pulseRead), done: make(chan struct{})}
}

func (*pulseReader) Format() byte { return proto.FormatFloat32LE }

func (r *pulseReader) Read(dst []byte) (int, error) {
	call := pulseRead{size: len(dst), reply: make(chan pulseReadResult, 1)}
	select {
	case r.calls <- call:
	case <-r.done:
		return 0, pulse.EndOfData
	}
	select {
	case result := <-call.reply:
		for i := range result.n {
			dst[i] = result.value
		}
		return result.n, result.err
	case <-r.done:
		return 0, pulse.EndOfData
	}
}

func (r *pulseReader) close() { r.once.Do(func() { close(r.done) }) }

func (r *pulseReader) next(t *testing.T, size int) pulseRead {
	t.Helper()
	select {
	case call := <-r.calls:
		if call.size != size {
			t.Fatalf("reader demand %d, want server credit %d", call.size, size)
		}
		return call
	case <-time.After(pulseTestTimeout):
		t.Fatalf("waiting for reader demand %d", size)
		return pulseRead{}
	}
}

func (r pulseRead) complete(n int, err error, value byte) {
	r.reply <- pulseReadResult{n: n, err: err, value: value}
}

type pulseFixture struct {
	server  *pulseServer
	client  *pulse.Client
	stream  *pulse.PlaybackStream
	reader  *pulseReader
	workers []<-chan struct{}
}

func newPulseFixture(t *testing.T, config pulseServerConfig) *pulseFixture {
	t.Helper()
	server := newPulseServer(t, config)
	client, err := pulse.NewClient(
		pulse.ClientServerString("unix:"+server.listener.Addr().String()),
		pulse.ClientTimeout(pulseTestTimeout),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	reader := newPulseReader()
	t.Cleanup(reader.close)
	stream, err := client.NewPlayback(reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &pulseFixture{server: server, client: client, stream: stream, reader: reader}
	t.Cleanup(func() {
		reader.close()
		stream.Stop()
		stream.Close()
		client.Close()
		// Optional only to allow the negative proof to compile against the
		// original dependency. The explicit Done contract test requires it.
		if owner, ok := any(stream).(interface{ Done() <-chan struct{} }); ok {
			pulseAwait(t, owner.Done(), "playback reader worker shutdown")
		}
		for _, done := range f.workers {
			pulseAwait(t, done, "test worker shutdown")
		}
	})
	return f
}

func (f *pulseFixture) async(fn func()) <-chan struct{} {
	done := make(chan struct{})
	f.workers = append(f.workers, done)
	go func() {
		defer close(done)
		fn()
	}()
	return done
}

func (f *pulseFixture) start(t *testing.T) {
	t.Helper()
	done := f.async(f.stream.Start)
	pulseAwait(t, done, "Start/Started handshake")
	pulseAwait(t, f.server.flushed, "Start Flush barrier")
	pulseAwait(t, f.server.uncorked, "Start uncork barrier")
}

// A reply is also a wire barrier: all earlier Request callbacks must have
// returned before the protocol reader can deliver this Flush reply.
func (f *pulseFixture) flush(t *testing.T) {
	t.Helper()
	err := f.client.RawRequest(&proto.FlushPlaybackStream{StreamIndex: f.stream.StreamIndex()}, nil)
	if err != nil {
		t.Fatalf("Flush reply blocked behind reader or grant callback: %v", err)
	}
	pulseAwait(t, f.server.flushed, "raw Flush barrier")
}

func pulseAwait(t *testing.T, done <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(pulseTestTimeout):
		t.Errorf("waiting for %s", description)
	}
}

// EOF has no public notification; observe the synchronized public Running state
// with a bounded yield loop, not a timing sleep or private state inspection.
func pulseWaitIdle(t *testing.T, stream *pulse.PlaybackStream) {
	t.Helper()
	deadline := time.NewTimer(pulseTestTimeout)
	defer deadline.Stop()
	for stream.Running() {
		select {
		case <-deadline.C:
			t.Fatal("reader EOF/error did not stop playback")
		default:
			runtime.Gosched()
		}
	}
}
