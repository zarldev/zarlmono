package db

import (
	"sync/atomic"
	"time"
)

// CheckpointProgress belongs to one BEFORE attempt. Its zero value is ready
// to use. It publishes counts only, never history content or session IDs.
type CheckpointProgress struct {
	waiting   atomic.Bool
	waitNanos atomic.Int64
	links     atomic.Int64
	bytes     atomic.Int64
	reused    atomic.Bool
}

// CheckpointStats reports actual work, not the total size of the conversation.
// ReplayBytes counts distinct payload bytes checked during this attempt.
type CheckpointStats struct {
	WaitingForWriter bool
	WriterWait       time.Duration
	ReplayLinks      int64
	ReplayBytes      int64
	ReusedPrefix     bool
}

// Snapshot may be called while the writer runs. Live counts are approximate;
// after the attempt returns all counters are final, even on failure.
func (p *CheckpointProgress) Snapshot() CheckpointStats {
	return CheckpointStats{
		WaitingForWriter: p.waiting.Load(), WriterWait: time.Duration(p.waitNanos.Load()),
		ReplayLinks: p.links.Load(), ReplayBytes: p.bytes.Load(), ReusedPrefix: p.reused.Load(),
	}
}

func (p *CheckpointProgress) finishWait(started time.Time) {
	if p.waiting.Swap(false) {
		p.waitNanos.Store(time.Since(started).Nanoseconds())
	}
}
