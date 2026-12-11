package pulse

import "github.com/jfreymuth/pulse/proto"

// notifyLocked wakes the worker and all control waiters. Signals carry no credit.
// Caller holds mu; protocol dispatch never waits for the audio source.
func (p *PlaybackStream) notifyLocked() {
	close(p.changed)
	p.changed = make(chan struct{})
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *PlaybackStream) addCredit(bytes int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != closed && p.state != serverLost {
		p.credit += bytes
		p.notifyLocked()
	}
}

func (p *PlaybackStream) markStarted() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == running {
		p.started = true
		p.notifyLocked()
	}
}

func (p *PlaybackStream) markUnderflow() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == running {
		p.underflow = true
	}
}

func (p *PlaybackStream) run() {
	defer func() {
		<-p.eventsDone
		close(p.done)
	}()
	front := make([]byte, p.createReply.BufferMaxLength)
	back := make([]byte, p.createReply.BufferMaxLength)
	for {
		p.mu.Lock()
		if p.state == closed || p.state == serverLost {
			p.mu.Unlock()
			return
		}
		if p.state != running || p.credit == 0 {
			p.mu.Unlock()
			<-p.wake
			continue
		}
		requested, generation := p.credit, p.generation
		p.mu.Unlock()

		front, back = ensurePlaybackBuffers(front, back, requested)
		n, err := p.r.Read(front[:requested])
		p.submitRead(front[:n], err, generation)
		front, back = back, front
	}
}

func (p *PlaybackStream) submitRead(data []byte, readErr error, generation uint64) {
	// Stop fences completed submissions, never the borrowed Reader.Read call.
	p.submit.Lock()
	defer p.submit.Unlock()
	p.mu.Lock()
	if p.generation != generation || (p.state != running && p.state != paused) {
		p.mu.Unlock()
		return // neither stale data nor stale EOF spends the server's credit
	}
	p.mu.Unlock()
	var sendErr error
	if len(data) > 0 {
		sendErr = p.c.c.Send(p.index, data)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if sendErr == nil {
		p.credit -= len(data)
	}
	// Connection loss can invalidate the generation during the socket write.
	if p.generation != generation || (p.state != running && p.state != paused) {
		return
	}
	if sendErr != nil {
		p.err = sendErr
		p.state = idle
		p.notifyLocked()
	} else if readErr != nil {
		if readErr != EndOfData {
			p.err = readErr
		}
		p.ended = true
		if p.state != paused {
			p.state = idle
		}
		p.notifyLocked()
	}
}

// Start flushes and starts an idle stream, waiting for the server's STARTED
// notification or a terminal transition. Flushing does not grant new credit:
// only CreatePlaybackStream.Missing and server REQUEST messages do that.
func (p *PlaybackStream) Start() {
	p.start.Lock()
	defer p.start.Unlock()
	p.mu.Lock()
	generation, ready := p.generation, p.state == idle
	p.mu.Unlock()
	if !ready {
		return
	}
	if err := p.c.c.Request(&proto.FlushPlaybackStream{StreamIndex: p.index}, nil); err != nil {
		p.failStart(generation, err)
		return
	}
	p.mu.Lock()
	if p.generation != generation || p.state != idle {
		p.mu.Unlock()
		return
	}
	p.generation++
	generation = p.generation
	p.state, p.started, p.underflow, p.err = running, false, false, nil
	p.ended = false
	p.notifyLocked()
	p.mu.Unlock()
	if err := p.c.c.Request(&proto.CorkPlaybackStream{StreamIndex: p.index, Corked: false}, nil); err != nil {
		p.failStart(generation, err)
		return
	}
	for {
		p.mu.Lock()
		finished := p.generation != generation || p.state != running || p.started
		changed := p.changed
		p.mu.Unlock()
		if finished {
			return
		}
		<-changed
	}
}

func (p *PlaybackStream) failStart(generation uint64, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation == generation && p.state != closed && p.state != serverLost {
		p.generation++
		p.err, p.state = err, idle
		p.notifyLocked()
	}
}

// Stop invalidates pending source reads and stops scheduling new reads. It does
// not wait for a borrowed reader to return. Already-submitted buffered audio may
// still play; a subsequent server flush discards it without resetting credit.
func (p *PlaybackStream) Stop() {
	p.submit.Lock()
	defer p.submit.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != closed && p.state != serverLost {
		p.generation++
		p.state = idle
		p.notifyLocked()
	}
}

// Pause corks playback immediately, retaining unspent server credit.
func (p *PlaybackStream) Pause() {
	p.submit.Lock()
	p.mu.Lock()
	generation, active := p.generation, p.state == running
	if active {
		// A pause keeps the same source: an in-flight read is still valid and
		// may fill the corked buffer. Only Stop invalidates those samples.
		p.state = paused
		p.notifyLocked()
	}
	p.mu.Unlock()
	p.submit.Unlock()
	if !active {
		return
	}
	if err := p.c.c.Request(&proto.CorkPlaybackStream{StreamIndex: p.index, Corked: true}, nil); err != nil {
		p.failStart(generation, err)
	}
}

// Resume uncorks a paused stream without manufacturing buffer demand.
func (p *PlaybackStream) Resume() {
	p.mu.Lock()
	if p.state != paused {
		p.mu.Unlock()
		return
	}
	generation := p.generation
	p.state, p.underflow = running, false
	if p.ended {
		p.state = idle // uncork the valid EOF tail, but do not read past it
	}
	p.notifyLocked()
	p.mu.Unlock()
	if err := p.c.c.Request(&proto.CorkPlaybackStream{StreamIndex: p.index, Corked: false}, nil); err != nil {
		p.failStart(generation, err)
	}
}

func (p *PlaybackStream) closeEvents() {
	p.eventsLock.Lock()
	defer p.eventsLock.Unlock()
	if p.events != nil {
		close(p.events)
		p.events = nil
	}
}

func (p *PlaybackStream) connectionLost() {
	p.mu.Lock()
	if p.state != closed && p.state != serverLost {
		p.generation++
		p.state, p.err = serverLost, ErrConnectionClosed
		p.notifyLocked()
	}
	p.mu.Unlock()
	p.closeEvents()
}

// Close closes the server stream and invalidates pending reads without waiting
// for an arbitrary borrowed Reader. Release that reader before waiting on Done.
func (p *PlaybackStream) Close() {
	p.submit.Lock()
	p.mu.Lock()
	alreadyClosed := p.state == closed || p.state == serverLost
	if !alreadyClosed {
		p.generation++
		p.state = closed
		p.notifyLocked()
	}
	p.mu.Unlock()
	p.submit.Unlock()
	if !alreadyClosed {
		p.c.mu.Lock()
		delete(p.c.playback, p.index)
		p.c.mu.Unlock()
		p.c.c.Request(&proto.DeletePlaybackStream{StreamIndex: p.index}, nil)
	}
	p.closeEvents()
}

// Done closes after the stream's read and volume-event workers exit. Close or
// connection loss stops admission; the reader's owner must release any Read
// already in progress. Stop alone leaves the worker available for a later Start.
func (p *PlaybackStream) Done() <-chan struct{} { return p.done }

// Closed reports whether the stream or its server connection has closed.
func (p *PlaybackStream) Closed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state == closed || p.state == serverLost
}

// Running reports whether the stream is currently playing.
func (p *PlaybackStream) Running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state == running
}

// Underflow reports any underflow since the last Start or Resume.
func (p *PlaybackStream) Underflow() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.underflow
}

// Error returns the last reader, protocol or connection error for the stream.
func (p *PlaybackStream) Error() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}
