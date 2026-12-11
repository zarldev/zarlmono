package playback_test

import (
	"errors"
	"io"
	"testing"

	"github.com/jfreymuth/pulse"
)

func TestPulseRestartConservesServerCredit(t *testing.T) {
	f := newPulseFixture(t, pulseServerConfig{missing: 100, target: 100, maximum: 200})
	f.start(t)
	f.reader.next(t, 100).complete(100, nil, 1)
	f.server.packet(t, 100, 1)

	f.server.grant(t, 20)
	old := f.reader.next(t, 20)
	// Stop must invalidate this borrow without waiting for Read to return.
	pulseAwait(t, f.async(f.stream.Stop), "Stop with blocked reader")
	restarted := f.async(f.stream.Start)
	pulseAwait(t, f.server.flushed, "restart Flush")
	old.complete(0, nil, 0)
	pulseAwait(t, restarted, "restart handshake")
	pulseAwait(t, f.server.uncorked, "restart uncork")
	// The original implementation adds Target=100 here and requests 120.
	f.reader.next(t, 20).complete(20, nil, 2)
	f.server.packet(t, 20, 2)

	for range 3 {
		f.stream.Stop()
		f.flush(t)
		f.start(t)
	}
	f.server.grant(t, 12)
	f.reader.next(t, 12).complete(12, nil, 3)
	f.server.packet(t, 12, 3)
}

func TestPulseInitialAndIdleCredit(t *testing.T) {
	for _, test := range []struct {
		name       string
		postCreate uint32
		idle       uint32
		want       int
	}{
		{name: "MissingNotTarget", want: 36},
		{name: "ImmediatePostCreateRequest", postCreate: 20, want: 56},
		{name: "IdleRequest", idle: 12, want: 48},
		{name: "CreateAndIdleRequests", postCreate: 20, idle: 12, want: 68},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newPulseFixture(t, pulseServerConfig{
				missing: 36, target: 100, maximum: 200, postCreate: test.postCreate,
			})
			if test.idle > 0 {
				f.server.grant(t, test.idle)
			}
			// Ensure post-create and idle notifications have been processed.
			f.flush(t)
			f.start(t)
			f.reader.next(t, test.want).complete(test.want, nil, 1)
			f.server.packet(t, test.want, 1)
		})
	}
}

func TestPulseBlockedReaderDoesNotBlockGrantCallbacks(t *testing.T) {
	f := newPulseFixture(t, pulseServerConfig{missing: 100, target: 100, maximum: 200})
	f.start(t)
	first := f.reader.next(t, 100)
	f.server.grant(t, 20)
	f.server.grant(t, 12)
	// A synchronous RawRequest must receive its reply while Read is blocked.
	f.flush(t)
	first.complete(100, nil, 1)
	f.server.packet(t, 100, 1)
	f.reader.next(t, 32).complete(32, nil, 2)
	f.server.packet(t, 32, 2)
}

func TestPulseShortReadsSpendOnlySentBytes(t *testing.T) {
	f := newPulseFixture(t, pulseServerConfig{missing: 100, target: 100, maximum: 200})
	f.start(t)
	for _, part := range []struct{ credit, sent int }{{100, 12}, {88, 8}, {80, 80}} {
		f.reader.next(t, part.credit).complete(part.sent, nil, 1)
		f.server.packet(t, part.sent, 1)
	}
	f.server.grant(t, 4)
	f.reader.next(t, 4).complete(4, nil, 2)
	f.server.packet(t, 4, 2)
}

func TestPulseStaleReaderResultCannotAffectRestart(t *testing.T) {
	readerError := errors.New("old reader generation")
	for _, test := range []struct {
		name string
		n    int
		err  error
	}{
		{name: "Bytes", n: 8},
		{name: "Error", err: readerError},
		{name: "EOF", err: io.EOF},
		{name: "EndOfData", err: pulse.EndOfData},
		{name: "BytesAndEOF", n: 8, err: io.EOF},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newPulseFixture(t, pulseServerConfig{missing: 100, target: 100, maximum: 200})
			f.start(t)
			old := f.reader.next(t, 100)
			pulseAwait(t, f.async(f.stream.Stop), "Stop with blocked reader")
			restarted := f.async(f.stream.Start)
			pulseAwait(t, f.server.flushed, "restart Flush")
			old.complete(test.n, test.err, 0xAA)
			pulseAwait(t, restarted, "restart handshake")
			pulseAwait(t, f.server.uncorked, "restart uncork")
			fresh := f.reader.next(t, 100)
			if !f.stream.Running() || f.stream.Error() != nil {
				t.Fatalf("stale read stopped/poisoned new generation: running=%v error=%v", f.stream.Running(), f.stream.Error())
			}
			fresh.complete(100, nil, 0xBB)
			// The ledger and contents reject both stale bytes and overspending.
			f.server.packet(t, 100, 0xBB)
		})
	}
}

func TestPulseEOFTailAndRemainingCreditSurviveRestart(t *testing.T) {
	for _, end := range []struct {
		name string
		err  error
	}{
		{name: "EOF", err: io.EOF},
		{name: "EndOfData", err: pulse.EndOfData},
	} {
		t.Run(end.name, func(t *testing.T) {
			f := newPulseFixture(t, pulseServerConfig{missing: 100, target: 100, maximum: 200})
			f.start(t)
			f.reader.next(t, 100).complete(12, end.err, 1)
			f.server.packet(t, 12, 1)
			pulseWaitIdle(t, f.stream)
			f.start(t)
			f.reader.next(t, 88).complete(88, nil, 2)
			f.server.packet(t, 88, 2)
		})
	}
}

func TestPulseOversizedDemandAndEOFRestart(t *testing.T) {
	const oldCapacity = 4194304
	const demand = 4320192
	f := newPulseFixture(t, pulseServerConfig{missing: demand, target: 100, maximum: oldCapacity})
	f.start(t)
	// Both alternating buffers must accommodate the real demand, not Max.
	f.reader.next(t, demand).complete(4, nil, 1)
	f.server.packet(t, 4, 1)
	f.reader.next(t, demand-4).complete(demand-4, pulse.EndOfData, 2)
	f.server.packet(t, demand-4, 2)
	pulseWaitIdle(t, f.stream)
	f.server.grant(t, 128)
	f.flush(t)
	f.start(t)
	f.reader.next(t, 128).complete(128, nil, 3)
	f.server.packet(t, 128, 3)
}
