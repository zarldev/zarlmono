package coderunner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

const (
	windowSize = 16
	batchLimit = 64
)

type digest = [sha256.Size]byte

// No call IDs, script text, paths, results or error strings are retained.
type observation struct {
	key, resource, revision, outcome digest
	success, preemptible             bool
	count                            int
}

type batch struct {
	observations          []observation
	incomplete, preempted bool
	spill                 digest
	offset                int
}

// This is the checkpoint: it lives outside the message list and so survives
// compaction. Only the last windowSize batches can support a new decision.
type checkpoint struct {
	history   []batch
	current   batch
	redundant int
	recovery  bool
	waits     []processWait
}

// Keep concurrent stream cursors independent. Alternating two stalled
// processes must not renew either deadline.
type processWait struct {
	waitUntil      time.Time
	process        digest
	stdout, stderr uint64
}

// LoopGuard owns one request's observation window. The workspace and policy
// are borrowed from the turn; child task IDs never share a checkpoint.
type LoopGuard struct {
	ws      code.Workspace
	plan    func() bool
	enforce bool
	outputs *program.OutputStore
	mu      sync.Mutex
	tasks   map[taskscope.ID]checkpoint
}

// NewLoopGuard constructs a trace-only guard unless enforcement is requested.
// The caller installs it on the runner and both tool boundaries of that turn.
func NewLoopGuard(ws code.Workspace, plan func() bool, enforce bool) *LoopGuard {
	return &LoopGuard{ws: ws, plan: plan, enforce: enforce, tasks: make(map[taskscope.ID]checkpoint)}
}

// ForgetTask retires all counters and digests on abandonment or a new request.
func (g *LoopGuard) ForgetTask(id taskscope.ID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.tasks, id)
}

func (c checkpoint) prior(key digest) (observation, digest) {
	for _, b := range slices.Backward(c.history) {
		for _, o := range b.observations {
			if o.key == key {
				return o, b.spill
			}
		}
	}
	return observation{}, digest{}
}

func (b *batch) add(o observation) {
	for _, old := range b.observations {
		if old.key == o.key {
			// Parallel copies count once. Conflicting answers are never stable evidence.
			if old != o {
				b.incomplete = true
			}
			return
		}
	}
	if len(b.observations) == batchLimit {
		b.incomplete = true
		return
	}
	b.observations = append(b.observations, o)
}

func (c *checkpoint) invalidate(resource digest) {
	for i, b := range c.history {
		c.history[i].observations = slices.DeleteFunc(b.observations, func(o observation) bool {
			return o.resource == resource || o.resource == (digest{})
		})
	}
	c.current.incomplete = true
	c.redundant = 0
	c.recovery = false
}

// FinishBatch commits once, after all sibling and nested calls have settled.
// A new range can make this batch useful without erasing other ranges' history.
func (g *LoopGuard) FinishBatch(ctx context.Context) runner.BatchDecision {
	id := taskscope.IDFrom(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.tasks[id]
	b := c.current
	c.current = batch{}
	defer func() { g.tasks[id] = c }()
	if b.preempted {
		c.recovery = true
		return runner.BatchDecision{}
	}
	if b.incomplete || len(b.observations) == 0 {
		return runner.BatchDecision{}
	}
	known := 0
	changed := false
	for i, o := range b.observations {
		old, _ := c.prior(o.key)
		count := 1
		if old.count > 0 {
			if old.outcome == o.outcome && old.success == o.success && old.revision == o.revision {
				known++
				count = old.count + 1
			} else {
				changed = true
			}
		}
		// A genuinely new file or range remains useful even beside nine
		// repeated observations; it must not trigger the near-duplicate cap.
		if old.count == 0 && o.resource != (digest{}) {
			changed = true
		}
		b.observations[i].count = count
	}
	if len(c.history) == windowSize {
		c.history = slices.Delete(c.history, 0, 1)
	}
	c.history = append(c.history, b)
	// Preserve failures for red/green comparisons and mixed batches, but
	// never run a second retry ladder over a failed-only decomposition.
	if !slices.ContainsFunc(b.observations, func(o observation) bool { return o.success }) {
		return runner.BatchDecision{}
	}
	if changed || known*10 < len(b.observations)*9 {
		c.redundant = 0
		c.recovery = false
		return runner.BatchDecision{}
	}
	c.redundant++
	pause := c.recovery || c.redundant >= 3 || c.redundant >= 2 && known == len(b.observations)
	c.recovery = c.redundant >= 2
	msg := fmt.Sprintf("%d of %d observations unchanged (%d redundant batches). Use existing evidence, change the target, or finish", known, len(b.observations), c.redundant)
	if b.spill != (digest{}) {
		msg += ". Use the previous program_output_read receipt and next_offset instead of rerunning"
	}
	return runner.BatchDecision{Message: msg, Count: c.redundant, Pause: pause, Trace: !g.enforce}
}

// CheckSingle refuses only a proven literal, local, unchanged read set. No
// result is ever served from the checkpoint, including on a permission change.
func (g *LoopGuard) CheckSingle(ctx context.Context, call tools.ToolCall) error {
	id := taskscope.IDFrom(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.tasks[id]
	if !g.enforce || c.recovery || len(c.history) == 0 {
		return nil
	}
	calls := []tools.ToolCall{call}
	if call.ToolName == program.ToolName {
		var ok bool
		if len(call.Arguments) != 1 {
			return nil
		}
		calls, ok = program.LiteralReads(call.Arguments.String("script", ""))
		if !ok {
			return nil
		}
	} else if call.ToolName != code.ToolNameRead {
		return nil
	}
	var spill digest
	for _, read := range calls {
		key, args, ok := readKey(ctx, read, g.plan())
		if !ok {
			return nil
		}
		prev, receipt := c.prior(key)
		if !prev.preemptible || (prev.count < 2 && receipt == (digest{})) || prev.revision != g.revision(args.Path) {
			return nil
		}
		if receipt != (digest{}) {
			if spill != (digest{}) && spill != receipt {
				return nil
			}
			spill = receipt
		}
	}
	hint := "Use the earlier tool result, read a new range, edit, or finish"
	if spill != (digest{}) {
		hint = "Use program_output_read with the previous overflow receipt, starting at offset 0 or the last next_offset"
	}
	payload := map[string]any{"kind": "no_progress", "last_completed_action": "read", "observations": len(calls), "missing_evidence": "no new range or revision", "next": hint}
	if spill != (digest{}) {
		receipt := g.outputs.LiveReceipt(spill)
		if receipt == "" {
			return nil
		}
		payload["prior_receipt"] = receipt
		for _, b := range slices.Backward(c.history) {
			if b.spill == spill {
				payload["offset"] = b.offset
				break
			}
		}
	}
	c.current.preempted = true
	g.tasks[id] = c
	body, _ := json.Marshal(payload)
	return tools.Validation("no_progress", string(body))
}

// TrackOutputs binds the turn's existing store during source construction.
// Only a digest crosses into checkpoints; the store owns expiry and revocation.
func (g *LoopGuard) TrackOutputs(store *program.OutputStore) program.OutputRetainer {
	g.outputs = store
	return trackedOutputs{g}
}

type trackedOutputs struct{ guard *LoopGuard }

func (s trackedOutputs) Retain(ctx context.Context, data []byte) (string, error) {
	g := s.guard
	token, err := g.outputs.Retain(ctx, data)
	if err != nil {
		return "", fmt.Errorf("retain program output: %w", err)
	}
	id := taskscope.IDFrom(ctx)
	g.mu.Lock()
	c := g.tasks[id]
	c.current.spill = sha256.Sum256([]byte(token))
	g.tasks[id] = c
	g.mu.Unlock()
	return token, nil
}

func (g *LoopGuard) advance(id taskscope.ID, token string, offset int) {
	key := sha256.Sum256([]byte(token))
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.tasks[id]
	for i, b := range c.history {
		if b.spill == key {
			c.history[i].offset = offset
		}
	}
}
