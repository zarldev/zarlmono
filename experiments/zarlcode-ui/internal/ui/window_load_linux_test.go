//go:build linux && cgo && ghostty

package ui_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"golang.org/x/sys/unix"
)

const (
	loadJobPrompt   = "Run the fixture job"
	loadAgentPrompt = "Delegate fixture work"
)

type loadedWindowModel struct {
	job                           processRequest
	streams                       interactiveStreams
	delegation                    delegationProvider
	parentStarted, childStarted   chan struct{}
	parentCanceled, childCanceled chan struct{}
}

func (*loadedWindowModel) Name() string { return "loaded-window-fixture" }

func (p *loadedWindowModel) Complete(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
	child := taskscope.DepthFrom(ctx) > 0
	var prompt string
	for _, message := range req.Messages {
		if message.Role == llm.RoleUser {
			prompt = message.Content
		}
	}
	if !child && prompt == loadJobPrompt {
		return p.job.Complete(ctx, req)
	}
	if !child && prompt != loadAgentPrompt {
		return p.streams.Complete(ctx, req)
	}
	stream := p.delegation.Complete(ctx, req)
	// The shared delegation fixture holds the parent after its plan and spawn
	// calls. Track that held call, not either of the short setup calls.
	started, canceled := p.parentStarted, p.parentCanceled
	if child {
		started, canceled = p.childStarted, p.childCanceled
	} else if p.delegation.rootCalls != 2 {
		return stream
	}
	return func(yield func(llm.CompletionChunk, error) bool) {
		close(started)
		stream(yield)
		if errors.Is(ctx.Err(), context.Canceled) {
			close(canceled)
		}
	}
}

func TestLoadedWindowSwitchAndClose(t *testing.T) {
	isolateReliabilityConfig(t)
	model := &loadedWindowModel{
		streams: interactiveStreams{requests: make(chan liveRequest, 1)},
		delegation: delegationProvider{
			finishRoot: make(chan struct{}), finishChild: make(chan struct{}),
		},
		parentStarted: make(chan struct{}), childStarted: make(chan struct{}),
		parentCanceled: make(chan struct{}), childCanceled: make(chan struct{}),
	}
	launch := sessionLaunch(t, model)
	settings := engine.NewSettings(launch.Store, nil, nil, launch.Root)
	for key, value := range map[string]string{
		prefs.KeySpawnEnabled:                  "on",
		prefs.KeySpawnDefaultExploreProvider:   prefs.ActiveModelTarget,
		prefs.KeySpawnDefaultVerifyProvider:    prefs.ActiveModelTarget,
		prefs.KeySpawnDefaultImplementProvider: prefs.ActiveModelTarget,
	} {
		if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, key, value); err != nil {
			t.Fatal(err)
		}
	}
	// Let the fixture terminate even if window teardown regresses. The cleanup
	// runs after the test's process-exit assertion, not before View.Close.
	t.Cleanup(func() {
		for _, gate := range []string{"follow", "detach", "quiet", "finish"} {
			releaseControlledJob(t, launch.Root, gate)
		}
	})

	var jobPID int
	var stream liveRequest
	if !t.Run("window", func(t *testing.T) {
		s := openScreen(t, launch)
		s.v.UI.ReducedMotion = true
		s.click("skip")
		send := func(prompt string) {
			s.click("draft")
			s.v.UI.TextInput(prompt)
			s.frames(2)
			s.click("send")
		}
		send(loadJobPrompt)
		waitForFrame(t, s, func() bool {
			return s.text("state") == "ready" && s.text("inspect-processes") == "Processes 1"
		})
		s.click("inspect-processes")
		if heading := s.text("inspect-heading"); !strings.Contains(heading, "running") {
			t.Fatalf("fixture job did not start: %q", heading)
		} else if _, err := fmt.Sscanf(heading, "PID %d", &jobPID); err != nil || jobPID <= 0 {
			t.Fatalf("could not identify fixture job from %q: %v", heading, err)
		}
		stream = model.streams.start(t, s, "Keep the first turn open")
		s.click("new")
		send(loadAgentPrompt)
		waitForFrame(t, s, func() bool {
			return strings.HasPrefix(s.text(delegationBadge), "1 sub-agent active · ")
		})

		waitForFrame(t, s, func() bool {
			select {
			case <-model.parentStarted:
			default:
				return false
			}
			select {
			case <-model.childStarted:
				return true
			default:
				return false
			}
		})
		// Both event producers advance while the second tab is selected.
		stream.output <- "private first-session reply"
		releaseControlledJob(t, launch.Root, "follow")
		s.click(delegationBadge)
		if got := s.accessible(); !strings.Contains(got, "Inspect the fixture independently") ||
			strings.Contains(got, "following-line") || strings.Contains(got, "private first-session reply") ||
			s.text("inspect-processes") == "Processes 1" {
			t.Fatal("child inspector lost its own events or included first-session events:", got)
		}

		selectSidebarRow(t, s, 0)
		if s.text("title") != loadJobPrompt || s.v.UI.Visible(delegationBadge) {
			t.Fatal("child badge leaked into the process session:", s.accessible())
		}
		s.click("inspect-processes")
		waitForFrame(t, s, func() bool {
			got := s.accessible()
			return strings.Contains(got, "following-line") && strings.Contains(got, "private first-session reply")
		})
		selectSidebarRow(t, s, 1)
		if s.text("title") != loadAgentPrompt || !strings.HasPrefix(s.text(delegationBadge), "1 sub-agent active · ") ||
			!s.v.UI.Visible("stop") || s.v.NextUpdate() < 0 {
			t.Fatal("switching lost the active parent or child:", s.accessible())
		}

		if got := s.accessible(); strings.Contains(got, "following-line") || strings.Contains(got, "private first-session reply") {
			t.Fatal("switching exposed first-session output in the child session:", got)
		}
		if err := unix.Kill(jobPID, 0); err != nil {
			t.Fatalf("fixture job exited before window shutdown: %v", err)
		}
		select {
		case <-stream.ended:
			t.Fatal("switching ended the first turn before window shutdown")
		default:
		}
	}) {
		return
	}

	for _, run := range []struct {
		name string
		done <-chan struct{}
	}{
		{name: "background turn", done: stream.ended},
		{name: "delegating turn cancellation", done: model.parentCanceled},
		{name: "child cancellation", done: model.childCanceled},
	} {
		select {
		case <-run.done:
		default:
			t.Errorf("%s still running after window teardown", run.name)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		err := unix.Kill(jobPID, 0)
		if errors.Is(err, unix.ESRCH) {
			break
		}
		if err != nil {
			t.Fatalf("check fixture process %d: %v", jobPID, err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("fixture process %d survived window teardown", jobPID)
		case <-tick.C:
		}
	}
}
