package ui_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// Provider calls block independently, so serialized admission or a globally
// routed cancellation cannot satisfy these tests by completing a turn early.
type interactiveStreams struct {
	requests chan liveRequest
}

type liveRequest struct {
	inputs []string
	output chan string
	ended  chan struct{}
}

func (interactiveStreams) Name() string { return "parallel-fixture" }

func (p interactiveStreams) Complete(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
	var inputs []string
	for _, m := range req.Messages {
		if m.Role == llm.RoleUser {
			inputs = append(inputs, m.Content)
		}
	}
	return func(yield func(llm.CompletionChunk, error) bool) {
		r := liveRequest{inputs: inputs, output: make(chan string, 4), ended: make(chan struct{})}
		defer close(r.ended)
		select {
		case p.requests <- r:
		case <-ctx.Done():
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case text, ok := <-r.output:
				if !ok || !yield(llm.CompletionChunk{Content: text}, nil) {
					return
				}
			}
		}
	}
}

func waitForFrame(t *testing.T, s *screen, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		s.frames(1)
		if time.Now().After(deadline) {
			t.Fatal("condition not reached:", s.accessible())
		}
	}
}

func (p interactiveStreams) next(t *testing.T, s *screen, prompt string) liveRequest {
	t.Helper()
	waitForFrame(t, s, func() bool { return len(p.requests) > 0 })
	r := <-p.requests
	if len(r.inputs) == 0 || r.inputs[len(r.inputs)-1] != prompt {
		t.Fatalf("want latest prompt %q, got %q", prompt, r.inputs)
	}
	s.frames(2)
	return r
}

func (p interactiveStreams) start(t *testing.T, s *screen, prompt string) liveRequest {
	t.Helper()
	s.click("draft")
	s.v.UI.TextInput(prompt)
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Control: true})
	return p.next(t, s, prompt)
}

func TestComposerLayout(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, sessionModel{}))
	u := s.v.UI
	s.click("skip")
	s.click("draft")
	send, _ := u.Lookup("send")
	measure := func() float64 {
		t.Helper()
		s.frames(3)
		b, _ := u.Bounds("draft")
		button, _ := u.Bounds("send")
		if b.Y+b.H > button.Y || b.X+b.W > 1280 || b.H < 40 || button.Y+button.H > 830 {
			t.Fatalf("composer overlaps actions or viewport: %v, send %v", b, button)
		}
		return b.H
	}
	empty := measure()
	u.TextInput("   ")
	if measure() != empty || !send.Disabled {
		t.Fatal("whitespace should not enable Send")
	}
	u.TextInput("one\ntwo\nthree\nfour")
	four := measure()
	if four <= empty || send.Disabled {
		t.Fatalf("multiline draft: empty %v, four lines %v, disabled %t", empty, four, send.Disabled)
	}
	s.capture("composer-multiline")
	pressCommandKey(t, s, f.KeyA, f.Modifiers{Control: true})
	u.TextInput(strings.Repeat("wrap this paragraph ", 50))
	wrapped := measure()
	if wrapped <= four || wrapped > 150 {
		t.Fatalf("expected a bounded editor for wrapped lines: %v", wrapped)
	}
	u.TextInput(strings.Repeat("\nmore", 30))
	if h := measure(); h != wrapped {
		t.Fatalf("editor grew past its limit: %v to %v", wrapped, h)
	}
	pressCommandKey(t, s, f.KeyEqual, f.Modifiers{Control: true})
	if h := measure(); h <= wrapped || h > 165 {
		t.Fatalf("zoom did not scale the editor: %v to %v", wrapped, h)
	}
	pressCommandKey(t, s, f.Key0, f.Modifiers{Control: true})
	s.click("new")
	if h := measure(); h != empty || !send.Disabled {
		t.Fatalf("draft height leaked to new session: %v", h)
	}
	s.click("sessions")
	if h := measure(); h != wrapped || !strings.Contains(s.text("draft"), "wrap this paragraph") {
		t.Fatal("switching tabs did not restore the large draft", h)
	}
}

func TestComposerRecoversConsumedEdit(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 3)}
	s := openScreen(t, sessionLaunch(t, p))
	u := s.v.UI
	s.click("skip")
	first := p.start(t, s, "First message")
	bar, _ := u.Bounds("agent-status")
	state, _ := u.Bounds("state")
	draft, _ := u.Bounds("draft")
	if !u.Visible("agent-status") || state.W < 12 || state.Y < bar.Y || bar.Y+bar.H > draft.Y || draft.Y-bar.Y-bar.H > 20 {
		t.Fatalf("running status %v not alongside draft %v", state, draft)
	}
	s.click("draft")
	u.TextInput("Already queued")
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	s.click("draft")
	u.TextInput("Independent draft")
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	if !u.Visible("stop") || u.Focused() == "draft" || s.text("draft") != "Independent draft" {
		t.Fatal("Escape while composing should only leave the editor")
	}
	s.click("queue-edit")
	s.click("queued-draft")
	pressCommandKey(t, s, f.KeyA, f.Modifiers{Control: true})
	u.TextInput("Edited follow-up")
	s.frames(2)
	first.output <- "done"
	close(first.output)
	second := p.next(t, s, "Already queued")
	s.click("queue-save")
	if !u.Visible("queue-notice") || s.text("queue-save") != "Add to draft" || s.text("queued-draft") != "Edited follow-up" {
		t.Fatal("the edit was lost when the runner took the original", s.accessible())
	}
	s.capture("composer-consumed-edit")
	s.click("queue-save")
	if got := s.text("draft"); got != "Independent draft\n\nEdited follow-up" || u.Visible("queue-count") || u.Visible("edit-queue") {
		t.Fatal("expected both drafts without sending", got)
	}
	second.output <- "finished"
	close(second.output)
	s.wait()
	if len(p.requests) != 0 {
		t.Fatal("recovered edit submitted unexpectedly")
	}
}

func TestComposerResumeQueue(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 3)}
	s := openScreen(t, sessionLaunch(t, p))
	u := s.v.UI
	s.click("skip")
	first := p.start(t, s, "Working")
	s.click("draft")
	u.TextInput("Follow up")
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	s.click("draft")
	u.TextInput("Keep this draft")
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	waitForFrame(t, s, func() bool { return s.text("state") == "stopped" })
	close(first.output)
	if s.text("send") != "Resume queue" || s.text("draft") != "Keep this draft" {
		t.Fatal("stopping should preserve the paused queue and draft", s.accessible())
	}
	s.click("send")
	second := p.next(t, s, "Follow up")
	second.output <- "finished"
	close(second.output)
	s.wait()
	if s.text("draft") != "Keep this draft" || s.text("send") != "Send" {
		t.Fatal("resuming consumed an independent draft")
	}
}

func TestComposerEnterSendsAndQueues(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 3)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	compose := func(first, second string) {
		t.Helper()
		s.click("draft")
		s.v.UI.TextInput(first)
		pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Shift: true})
		if got := s.text("draft"); got != first+"\n" {
			t.Fatalf("Shift+Enter did not insert a newline: %q", got)
		}
		s.v.UI.TextInput(second)
		pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
		if got := s.text("draft"); got != "" {
			t.Fatalf("Enter did not submit: %q", got)
		}
	}
	compose("First", "message")
	first := p.next(t, s, "First\nmessage")
	compose("Next", "message")
	if !strings.Contains(s.text("queue-count"), "Next message") || len(p.requests) != 0 {
		t.Fatal("follow-up was not queued", s.accessible())
	}
	first.output <- "done"
	close(first.output)
	second := p.next(t, s, "Next\nmessage")
	second.output <- "finished"
	close(second.output)
	s.wait()
}

func TestConcurrentSessionIsolation(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 4)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	first := p.start(t, s, "First conversation")
	s.click("new")
	second := p.start(t, s, "Other conversation")
	if got := s.text("send"); got != "Queue" {
		t.Fatalf("busy composer action = %q, want Queue", got)
	}
	if len(second.inputs) != 1 || !s.v.UI.Visible("stop") || s.v.UI.Visible("return-to-run") {
		t.Fatal("second turn was not independent", s.accessible())
	}
	first.output <- "first stream content"
	second.output <- "second stream content"
	waitForFrame(t, s, func() bool { return strings.Contains(s.accessible(), "second stream content") })
	if strings.Contains(s.accessible(), "first stream content") {
		t.Fatal("background reply appeared in selected transcript")
	}
	s.click("draft")
	s.v.UI.TextInput("second follow-up")
	s.click("send")
	if !strings.Contains(s.text("queue-count"), "second follow-up") {
		t.Fatal("missing queued follow-up", s.accessible())
	}
	stop, _ := s.v.UI.Bounds("stop")
	submit, _ := s.v.UI.Bounds("send")
	button, _ := s.v.UI.Lookup("send")
	if gap := submit.X - stop.X - stop.W; gap < 0 || gap > 10 || !strings.Contains(button.Tooltip, "Enter to submit") || !strings.Contains(button.Tooltip, "Shift+Enter") {
		t.Fatalf("Stop and Queue should be adjacent with the shortcut in the tooltip: gap %g, tooltip %q", gap, button.Tooltip)
	}
	s.capture("desktop-queued")
	clickNamedRow(t, s, "First conversation, running")
	if got := s.accessible(); !strings.Contains(got, "first stream content") || strings.Contains(got, "second follow-up") {
		t.Fatal("wrong active thread or leaked queue", got)
	}
	s.click("stop")
	waitForFrame(t, s, func() bool { return s.text("state") == "stopped" })
	select {
	case <-first.ended:
	default:
		t.Fatal("first provider did not stop")
	}
	select {
	case <-second.ended:
		t.Fatal("stopping the first turn cancelled the second")
	default:
	}
	if !s.v.UI.Visible("retry") || s.v.NextUpdate() < 0 {
		t.Fatal("stopped thread blocked by a running sibling")
	}
	close(second.output)
	follow := p.next(t, s, "second follow-up")
	if len(follow.inputs) != 2 || follow.inputs[0] != "Other conversation" {
		t.Fatalf("wrong follow-up history: %v", follow.inputs)
	}
	follow.output <- "follow-up result"
	close(follow.output)
	s.wait()
	if got := s.accessible(); !strings.Contains(got, "Other conversation, completed") || strings.Contains(got, "follow-up result") {
		t.Fatal("background completion status or isolation", got)
	}
	clickNamedRow(t, s, "Other conversation, completed")
	if got := s.accessible(); !strings.Contains(got, "follow-up result") || strings.Contains(got, "first stream content") || s.v.UI.Visible("queue-count") {
		t.Fatalf("wrong settled conversation: %s", got)
	}
}

func TestConcurrentSessionPersistence(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 2)}
	launch := sessionLaunch(t, p)
	s := openScreen(t, launch)
	s.click("skip")
	first := p.start(t, s, "Store one")
	s.click("home")
	s.click("start-prompt")
	s.v.UI.TextInput("Store two")
	s.frames(2)
	s.click("start-new")
	second := p.next(t, s, "Store two")
	second.output <- "second saved answer"
	first.output <- "first saved answer"
	close(second.output)
	close(first.output)
	s.wait()
	rows, err := launch.Store.ListSessionSummaries(t.Context(), launch.Root)
	if err != nil || len(rows) != 2 || rows[0].ID == rows[1].ID {
		t.Fatalf("expected two separate saves: %+v, %v", rows, err)
	}
	if !strings.Contains(s.accessible(), "second saved answer") || strings.Contains(s.accessible(), "first saved answer") {
		t.Fatal("wrong saved reply", s.accessible())
	}
}

func TestClosingConcurrentSessions(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 2)}
	var first, second liveRequest
	t.Run("window", func(t *testing.T) {
		s := openScreen(t, sessionLaunch(t, p))
		s.click("skip")
		first = p.start(t, s, "Close one")
		s.click("new")
		second = p.start(t, s, "Close two")
	})
	for _, r := range []liveRequest{first, second} {
		select {
		case <-r.ended:
		default:
			t.Fatalf("provider still active after window close: %v", r.inputs)
		}
	}
}

func TestStreamingDisplay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reduced bool
	}{{"paced", false}, {"reduced motion", true}} {
		t.Run(tc.name, func(t *testing.T) {
			p := interactiveStreams{requests: make(chan liveRequest, 1)}
			s := openScreen(t, sessionLaunch(t, p))
			s.click("skip")
			s.v.UI.ReducedMotion = tc.reduced
			r := p.start(t, s, "show a burst")
			const burst = "👩‍💻 Stream **this** smoothly with é and a final word"
			r.output <- burst
			waitForFrame(t, s, func() bool { return strings.Contains(s.accessible(), "👩") })
			got := s.accessible()
			if !utf8.ValidString(got) || !strings.Contains(got, "👩‍💻") || strings.Contains(got, "final word") != tc.reduced {
				t.Fatalf("unexpected first paint: %q", got)
			}
			waitForFrame(t, s, func() bool { return strings.Contains(s.accessible(), "final word") })
			r.output <- ". Settled."
			close(r.output)
			s.wait()
			if got := s.accessible(); strings.Count(got, "Settled.") != 1 || strings.Count(got, "Stream this") != 1 || strings.Contains(got, "**this**") {
				t.Fatalf("wrong settled text: %s", got)
			}
		})
	}
}
