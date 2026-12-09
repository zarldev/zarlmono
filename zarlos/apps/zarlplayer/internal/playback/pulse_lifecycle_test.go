package playback_test

import (
	"io"
	"testing"

	"github.com/jfreymuth/pulse"
)

func TestPulseStopCloseAndConnectionLossReleaseStart(t *testing.T) {
	for _, action := range []string{"Stop", "Close", "ConnectionLoss"} {
		t.Run(action, func(t *testing.T) {
			f := newPulseFixture(t, pulseServerConfig{
				missing: 100, target: 100, maximum: 200, omitStarted: true,
			})
			started := f.async(f.stream.Start)
			pulseAwait(t, f.server.flushed, "Start Flush")
			pulseAwait(t, f.server.uncorked, "Start waiting for Started")
			// The reader is borrowed while Start awaits a server notification
			// that this fake deliberately never sends.
			f.reader.next(t, 100)
			switch action {
			case "Stop":
				pulseAwait(t, f.async(f.stream.Stop), "Stop")
			case "Close":
				pulseAwait(t, f.async(f.stream.Close), "Close")
			case "ConnectionLoss":
				f.server.disconnect()
			}
			pulseAwait(t, started, "Start released without Started")
			if f.stream.Running() {
				t.Fatal("interrupted Start left playback running")
			}
		})
	}
}

func TestPulseEOFReleasesStart(t *testing.T) {
	for _, end := range []struct {
		name string
		err  error
	}{
		{name: "EOF", err: io.EOF},
		{name: "EndOfData", err: pulse.EndOfData},
	} {
		t.Run(end.name, func(t *testing.T) {
			f := newPulseFixture(t, pulseServerConfig{
				missing: 100, target: 100, maximum: 200, omitStarted: true,
			})
			started := f.async(f.stream.Start)
			pulseAwait(t, f.server.flushed, "Start Flush")
			pulseAwait(t, f.server.uncorked, "Start waiting for Started")
			f.reader.next(t, 100).complete(0, end.err, 0)
			pulseAwait(t, started, "EOF released Start without Started")
			pulseWaitIdle(t, f.stream)
		})
	}
}

func TestPulseDoneTracksReaderWorkerExit(t *testing.T) {
	for _, test := range []struct {
		name    string
		missing uint32
	}{
		{name: "BorrowedReader", missing: 100},
		{name: "IdleWorker"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newPulseFixture(t, pulseServerConfig{missing: test.missing, target: 100, maximum: 200})
			owner, ok := any(f.stream).(interface{ Done() <-chan struct{} })
			if !ok {
				t.Fatal("PlaybackStream must expose Done() <-chan struct{}")
			}
			f.start(t)
			if test.missing > 0 {
				f.reader.next(t, int(test.missing))
			}
			pulseAwait(t, f.async(f.stream.Close), "Close without waiting for borrowed Read")
			if test.missing > 0 {
				select {
				case <-owner.Done():
					t.Error("Done closed before the borrowed reader returned")
				default:
				}
			}
			// The stream does not own the reader: its owner must release the
			// borrowed Read before waiting for the worker's completion.
			f.reader.close()
			pulseAwait(t, owner.Done(), "reader worker completion")
			if !f.stream.Closed() {
				t.Fatal("closed stream reports open after worker completion")
			}
		})
	}
}
