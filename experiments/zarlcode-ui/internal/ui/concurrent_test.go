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
