package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	platformruntime "github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/platform/runtime"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// Thread holds only the window projection. LiveRunner owns the conversation
// context, tools, turn transitions and all provider calls across follow-ups.
type Thread struct {
	host         *runtime
	projection   *platformruntime.Projector
	results      map[int]string
	usage        usageProjection
	lastDuration time.Duration
	hint         string
	live         *engine.LiveRunner // published via feed only after successful initialization
	activity
	active            *turn
	history           []message
	imageCounts       map[int]int
	prompt            string
	failure           error
	failedAttachments []llm.ContentPart
	savedID           string
}

type turn struct {
	reply       strings.Builder // Owned by Poll; the turn stays at a stable address.
	started     time.Time
	cancel      context.CancelFunc
	done        chan struct{}
	err         error // published by closing done
	saveErr     error
	stopping    bool
	reason      runner.TerminalReason
	rootID      string
	attachments []llm.ContentPart
}

// RuntimeSnapshot returns the latest immutable harness projection for this thread.
func (t *Thread) RuntimeSnapshot() platformruntime.Snapshot {
	if t.projection == nil {
		return platformruntime.Snapshot{Agents: make(map[string]platformruntime.Agent)}
	}
	return t.projection.Snapshot()
}

// ResultRun resolves a completed assistant message to its own run, not the
// most recently active tool. The returned evidence is a value snapshot.
func (t *Thread) ResultRun(index int) (platformruntime.Agent, bool) {
	id, ok := t.results[index]
	if !ok {
		return platformruntime.Agent{}, false
	}
	return t.projection.Agent(id)
}

func (t *Thread) linkResult(index int, id string) {
	if t.results == nil {
		t.results = make(map[int]string)
	}
	t.results[index] = id
}

// LastDuration returns the last settled root turn duration, if reported.
func (t *Thread) LastDuration() time.Duration { return t.lastDuration }

// CallsForTask lists occurrence handles, including coordination calls omitted from chat.
func (t *Thread) CallsForTask(task string) []int {
	var ids []int
	for i, call := range t.calls {
		if call.TaskID == task {
			ids = append(ids, i+1)
		}
	}
	return ids
}

// RunningSince includes runner startup and queue promotion but excludes
// time the prompt spent waiting in the follow-up queue.
func (t *Thread) RunningSince() time.Time {
	if t.active == nil {
		return time.Time{}
	}
	return t.active.started
}

// Send starts a harness turn. The view polls until settlement or calls Close.
func (t *Thread) Send(parent context.Context, setup Launch, prompt string) bool {
	return t.begin(parent, setup, prompt, nil, nil)
}

func newRuntime() *runtime {
	return &runtime{feed: feed{events: make(chan update, 128), closed: make(chan struct{})}}
}

func (t *Thread) begin(parent context.Context, setup Launch, prompt string, attachments []llm.ContentPart, reservation *engine.RuntimeReservation) bool {
	if t.active != nil || strings.TrimSpace(prompt) == "" {
		return false
	}
	if t.host == nil {
		t.host = newRuntime()
	}
	if t.projection == nil {
		t.projection = platformruntime.NewProjector()
	}
	t.hint, t.lastDuration = "", 0
	t.usage.resetNotices()
	host := t.host
	ctx, cancel := context.WithCancel(parent)
	r := &turn{started: time.Now(), cancel: cancel, done: make(chan struct{}), attachments: attachments}
	t.active, t.prompt, t.failure, t.failedAttachments = r, prompt, nil, nil
	t.appendUser(prompt, len(attachments))
	go func() {
		defer close(r.done)
		defer cancel()
		if reservation != nil {
			defer reservation.Release()
		}
		host.recordTurn(prompt, attachmentMetadata(attachments))
		if host.live == nil {
			if err := host.open(ctx, setup); err != nil {
				r.err = fmt.Errorf("open workspace harness: %w", err)
				return
			}
		}
		target := host.live.RunTarget()
		host.meter.begin(target)
		host.emit(update{ready: host.live, window: target.Window})
		if reservation != nil {
			r.err = reservation.RunTurn(ctx, prompt, attachments)
		} else {
			switch {
			case len(attachments) == 0:
				r.err = host.live.RunTurn(ctx, prompt)
			case host.supportsImages():
				r.err = host.live.RunTurnWithAttachments(ctx, prompt, attachments)
			default:
				r.err = errImageInput
			}
		}
		if r.err == nil && ctx.Err() == nil && setup.Store != nil {
			r.saveErr = host.save(ctx, setup.Store)
		}
	}()
	return true
}

func (t *Thread) flushReply() {
	if reply := t.Reply(); reply != "" {
		t.history = append(t.history, message{"zarlcode", reply})
		t.active.reply.Reset()
	}
}

// Poll drains a bounded batch without holding the window on model or tool I/O.
func (t *Thread) Poll() bool {
	changed, _ := t.PollFrame()
	return changed
}

// PollFrame also reports whether the only changes were assistant text deltas.
// In that case the window can update the reply without rebuilding other panels.
func (t *Thread) PollFrame() (changed, textOnly bool) {
	r := t.active
	if r == nil {
		return false, false
	}
	textOnly = true
	for range cap(t.host.events) {
		select {
		case e := <-t.host.events:
			changed = true
			if e.text != "" {
				r.reply.WriteString(e.text)
				continue
			}
			textOnly = false
			switch {
			case e.ready != nil:
				t.live = e.ready
				t.usage.Window = e.window
			case e.mode != nil:
				if t.live != nil && e.mode.Generation == t.live.AppliedMode().Generation {
					t.recordMode(*e.mode)
				}
			case e.activity != nil:
				switch event := e.activity.(type) {
				case platformruntime.Event:
					t.projection.Apply(event)
				case usageUpdate:
					t.usage.apply(event)
				default:
					t.project(event)
				}
			case e.reason != "":
				r.reason, t.hint, t.lastDuration, r.rootID = e.reason, e.hint, e.duration, e.rootID
				t.usage.retry, t.usage.terminal = "", e.rateLimit
				t.usage.updateNotice()
			case e.block.speaker != "":
				t.flushReply()
				t.history = append(t.history, e.block)
			}
		default:
			select {
			case <-r.done:
				if len(t.host.events) > 0 {
					continue
				}
				t.interruptOpenCalls()
				if r.reply.Len() != 0 && r.rootID != "" {
					t.linkResult(len(t.history), r.rootID)
				}
				t.flushReply()
				t.active = nil
				switch {
				case r.stopping:
					t.hint = ""
					t.failure = context.Canceled
				case r.reason == runner.TerminalCancelled:
					t.failure = context.Canceled
				case r.err != nil:
					t.failure = r.err
				case r.reason != runner.TerminalCompleted:
					t.failure = fmt.Errorf("turn ended: %s", r.reason)
				}
				if t.failure != nil {
					t.failedAttachments = r.attachments
					t.history = append(t.history, message{"session", t.Status()})
				}
				if r.saveErr != nil {
					t.history = append(t.history, message{"session", "Could not save this turn. This window still has its context."})
				} else if t.host.revision != 0 {
					t.savedID = t.host.record.ID
				}
				return true, false
			default:
				return changed, changed && textOnly
			}
		}
	}
	return changed, changed && textOnly
}

// Busy includes the cancellation drain.
func (t *Thread) Busy() bool { return t.active != nil }

// Stop cancels the current harness turn without discarding completed work.
func (t *Thread) Stop() {
	if t.active != nil {
		t.active.stopping = true
		t.active.cancel()
	}
}

// Close wakes blocked callbacks, joins the turn and then closes its dependencies.
func (t *Thread) Close() {
	if t.host == nil {
		return
	}
	close(t.host.closed)
	if t.active != nil {
		t.Stop()
		<-t.active.done
		t.active = nil
	}
	t.host.close()
	t.host = nil
	t.live = nil
	t.failedAttachments = nil
}

// FailedPrompt returns the last interrupted prompt for deliberate retry.
func (t *Thread) FailedPrompt() string {
	if t.failure != nil {
		return t.prompt
	}
	return ""
}

// Status excludes provider error bodies and tool arguments.
func (t *Thread) Status() string {
	switch {
	case t.active != nil && t.active.stopping:
		return "stopping"
	case t.active != nil:
		return "running"
	case t.failure != nil && t.hint != "":
		return t.hint
	case errors.Is(t.failure, context.Canceled):
		return "stopped"
	case t.failure != nil:
		if hint := failureHint(t.failure); hint != "" {
			return hint
		}
		return "turn failed"
	default:
		return "ready"
	}
}

// Len returns the number of visible transcript blocks.
func (t *Thread) Len() int { return len(t.history) }

// Message returns a completed block for the virtualized view.
func (t *Thread) Message(index int) (string, string) { m := t.history[index]; return m.speaker, m.text }

// Reply is the unfinished assistant segment, not the engine's message history.
func (t *Thread) Reply() string {
	if t.active == nil {
		return ""
	}
	return t.active.reply.String()
}

// SavedID identifies the last successfully committed desktop continuation.
func (t *Thread) SavedID() string { return t.savedID }
