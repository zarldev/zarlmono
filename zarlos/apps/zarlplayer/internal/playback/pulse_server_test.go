package playback_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"
)

// pulseServer implements just the native protocol exercised by playback. It
// grants only Missing and explicit Request notifications: Flush never invents
// credit. Its ledger checks every audio packet against that grant budget.
// Protocol 11 deliberately keeps the wire fixture independent of newer optional
// device information; it still exercises the real client and playback workers.
type pulseServer struct {
	listener net.Listener
	config   pulseServerConfig
	done     chan struct{}
	packets  chan []byte
	uncorked chan struct{}
	flushed  chan struct{}

	mu      sync.Mutex
	conn    net.Conn
	credit  int
	err     error
	writeMu sync.Mutex
}

type pulseServerConfig struct {
	missing     uint32
	target      uint32
	maximum     uint32
	postCreate  uint32
	omitStarted bool
}

func newPulseServer(t *testing.T, config pulseServerConfig) *pulseServer {
	t.Helper()
	directory := t.TempDir()
	// Never read the desktop user's authentication cookie, even when present.
	t.Setenv("PULSE_COOKIE", filepath.Join(directory, "absent-cookie"))
	listener, err := net.Listen("unix", filepath.Join(directory, "native"))
	if err != nil {
		t.Fatal(err)
	}
	s := &pulseServer{
		listener: listener,
		config:   config,
		done:     make(chan struct{}),
		// Bounded wire observations allow the server to reply while a test is
		// arranging its next barrier. Tests send fewer than 64 packets/starts.
		packets:  make(chan []byte, 64),
		uncorked: make(chan struct{}, 64),
		flushed:  make(chan struct{}, 64),
		credit:   int(config.missing),
	}
	t.Cleanup(func() {
		s.disconnect()
		listener.Close()
		pulseAwait(t, s.done, "fake server shutdown")
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.err != nil {
			t.Error(s.err)
		}
	})
	go func() {
		defer close(s.done)
		err := s.serve()
		if err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, io.EOF) {
			s.mu.Lock()
			s.err = err
			s.mu.Unlock()
		}
	}()
	return s
}

func (s *pulseServer) serve() error {
	conn, err := s.listener.Accept()
	if err != nil {
		return fmt.Errorf("accept fake Pulse connection: %w", err)
	}
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
	defer conn.Close()
	for {
		index, payload, err := readPulsePacket(conn)
		if err != nil {
			return err
		}
		if index != math.MaxUint32 {
			if err := s.audio(index, payload); err != nil {
				return err
			}
			continue
		}
		if len(payload) < 10 || payload[0] != 'L' || payload[5] != 'L' {
			return fmt.Errorf("invalid native control header: %x", payload)
		}
		op := binary.BigEndian.Uint32(payload[1:5])
		tag := binary.BigEndian.Uint32(payload[6:10])
		if err := s.reply(op, tag, payload[10:]); err != nil {
			return err
		}
	}
}

func (s *pulseServer) audio(index uint32, payload []byte) error {
	if index != 0 {
		return fmt.Errorf("audio stream index %d, want 0", index)
	}
	s.mu.Lock()
	s.credit -= len(payload)
	credit := s.credit
	s.mu.Unlock()
	if credit < 0 {
		return fmt.Errorf("audio exceeds server credit by %d bytes", -credit)
	}
	s.packets <- payload
	return nil
}

func (s *pulseServer) reply(op, tag uint32, args []byte) error {
	var values []uint32
	switch op {
	case proto.OpAuth:
		values = []uint32{11}
	case proto.OpSetClientName:
		values = []uint32{0}
	case proto.OpCreatePlaybackStream:
		values = []uint32{0, 0, s.config.missing, s.config.maximum, s.config.target, 4, 4}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.control(proto.OpReply, tag, values...); err != nil {
		return err
	}
	if op == proto.OpFlushPlaybackStream {
		s.flushed <- struct{}{}
	}
	if op == proto.OpCreatePlaybackStream && s.config.postCreate > 0 {
		// Send immediately after the reply, not after NewPlayback returns.
		return s.grantLocked(s.config.postCreate)
	}
	if op == proto.OpCorkPlaybackStream && len(args) == 6 && args[5] == '0' {
		s.uncorked <- struct{}{}
		if !s.config.omitStarted {
			return s.control(proto.OpStarted, math.MaxUint32, 0)
		}
	}
	return nil
}

func (s *pulseServer) grant(t *testing.T, amount uint32) {
	t.Helper()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.grantLocked(amount); err != nil {
		t.Fatal(err)
	}
}

func (s *pulseServer) grantLocked(amount uint32) error {
	s.mu.Lock()
	s.credit += int(amount)
	s.mu.Unlock()
	return s.control(proto.OpRequest, math.MaxUint32, 0, amount)
}

// control is serialized with every other write so native packet boundaries
// cannot interleave between server replies and test-injected notifications.
func (s *pulseServer) control(op, tag uint32, values ...uint32) error {
	payload := make([]byte, 0, 10+5*len(values))
	for _, value := range append([]uint32{op, tag}, values...) {
		payload = append(payload, 'L')
		payload = binary.BigEndian.AppendUint32(payload, value)
	}
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(payload)))
	packet = binary.BigEndian.AppendUint32(packet, math.MaxUint32)
	packet = binary.BigEndian.AppendUint64(packet, 0)
	packet = binary.BigEndian.AppendUint32(packet, 0)
	packet = append(packet, payload...)
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	_, err := conn.Write(packet)
	if err != nil {
		return fmt.Errorf("write fake Pulse control: %w", err)
	}
	return nil
}

func (s *pulseServer) disconnect() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		s.conn.Close()
	}
}

func (s *pulseServer) packet(t *testing.T, size int, value byte) {
	t.Helper()
	select {
	case data := <-s.packets:
		if len(data) != size {
			t.Fatalf("audio packet size %d, want %d", len(data), size)
		}
		for _, b := range data {
			if b != value {
				t.Fatalf("audio byte %x, want %x (stale generation sent)", b, value)
			}
		}
	case <-time.After(pulseTestTimeout):
		t.Fatal("waiting for audio packet")
	}
}

func readPulsePacket(r io.Reader) (uint32, []byte, error) {
	var header [20]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, fmt.Errorf("read fake Pulse packet header: %w", err)
	}
	length := binary.BigEndian.Uint32(header[:4])
	if length > 8<<20 {
		return 0, nil, fmt.Errorf("unexpected native packet length %d", length)
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, fmt.Errorf("read fake Pulse packet payload: %w", err)
	}
	return binary.BigEndian.Uint32(header[4:8]), payload, nil
}
