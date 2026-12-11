package playback_test

import (
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/jfreymuth/pulse/proto"
)

type pulseShortTransport struct {
	mu     sync.Mutex
	writes int
	failAt int
	once   sync.Once
	closed chan struct{}
}

func (r *pulseShortTransport) Read([]byte) (int, error) {
	<-r.closed
	return 0, io.EOF
}

func (r *pulseShortTransport) Write(data []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(data) == 0 {
		return 0, nil
	}
	r.writes++
	if r.writes == r.failAt {
		return len(data) / 2, nil // A malformed Writer must not corrupt the next packet.
	}
	return len(data), nil
}

func (r *pulseShortTransport) Close() error {
	r.once.Do(func() { close(r.closed) })
	return nil
}

func TestPulsePartialPacketWriteIsTerminal(t *testing.T) {
	for _, test := range []struct {
		name   string
		failAt int
	}{{name: "Header", failAt: 1}, {name: "Payload", failAt: 2}} {
		t.Run(test.name, func(t *testing.T) {
			transport := &pulseShortTransport{failAt: test.failAt, closed: make(chan struct{})}
			client := &proto.Client{}
			client.Open(transport)
			t.Cleanup(func() {
				transport.Close()
				if owner, ok := any(client).(interface{ Done() <-chan struct{} }); ok {
					pulseAwait(t, owner.Done(), "protocol reader shutdown")
				}
			})
			for range 2 {
				if err := client.Send(0, []byte("samples!")); !errors.Is(err, io.ErrShortWrite) {
					t.Fatalf("packet failure not retained: %v", err)
				}
			}
			transport.mu.Lock()
			writes := transport.writes
			transport.mu.Unlock()
			if writes != test.failAt {
				t.Fatalf("reused a partially written native connection: writes=%d, want %d", writes, test.failAt)
			}
			pulseAwait(t, transport.closed, "terminal packet failure closes transport")
		})
	}
}
