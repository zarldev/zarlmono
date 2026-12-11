package playback_test

import (
	"io"
	"testing"
)

func TestPulsePausePreservesBorrowedSamples(t *testing.T) {
	for _, test := range []struct {
		name         string
		beforeResume bool
		end          error
	}{
		{name: "DuringPause", beforeResume: true},
		{name: "AfterResume"},
		{name: "EOFDuringPause", beforeResume: true, end: io.EOF},
		{name: "EOFAfterResume", end: io.EOF},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newPulseFixture(t, pulseServerConfig{missing: 100, target: 100, maximum: 200})
			f.start(t)
			borrowed := f.reader.next(t, 100)
			f.stream.Pause()
			if test.beforeResume {
				borrowed.complete(12, test.end, 1)
				f.server.packet(t, 12, 1)
			}
			f.stream.Resume()
			pulseAwait(t, f.server.uncorked, "Resume uncork")
			if !test.beforeResume {
				borrowed.complete(12, test.end, 1)
				f.server.packet(t, 12, 1)
			}
			if test.end != nil {
				pulseWaitIdle(t, f.stream)
				f.start(t)
			}
			f.reader.next(t, 88).complete(88, nil, 2)
			f.server.packet(t, 88, 2)
		})
	}
}
