//go:build linux && cgo && ghostty

package ui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type controlledJob struct{ calls atomic.Int32 }

func (*controlledJob) Name() string { return "fixture" }

func (p *controlledJob) Complete(_ context.Context, _ llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		if p.calls.Add(1) != 1 {
			yield(llm.CompletionChunk{Content: "Test job is running."}, nil)
			return
		}
		arguments := `{"background":true,"command":"trap 'echo TERM received; : > term-received; while [ ! -f allow-stop ]; do sleep .05; done; echo final shutdown line >&2; exit 0' TERM; ` +
			`echo http://127.0.0.1:8765; : fixture-private-launch-argument; : > process-ready; while [ ! -f exit-naturally ]; do sleep .05; done"}`
		yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "controlled-job", Type: "function", Function: llm.ToolCallFunction{Name: "bash", Arguments: arguments}}}}, nil)
	}
}

func openControlledJob(t *testing.T) (*screen, string, *controlledJob) {
	t.Helper()
	job := &controlledJob{}
	launch := sessionLaunch(t, job)
	launch.Store = nil
	s := openScreen(t, launch)
	s.click("draft")
	s.v.UI.TextInput("Manage the test job")
	s.frames(2)
	s.click("send")
	waitForFrame(t, s, func() bool {
		_, err := os.Stat(filepath.Join(launch.Root, "process-ready"))
		return err == nil && s.text("state") == "ready" && s.text("inspect-processes") == "Processes 1"
	})
	s.click("inspect-processes")
	return s, launch.Root, job
}

func releaseControlledJob(t *testing.T, root, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestProcessStopConfirmationAndRestartDraft(t *testing.T) {
	s, root, job := openControlledJob(t)
	u := s.v.UI
	if u.Visible("process-restart-draft") {
		t.Fatal("restart-draft action was offered for a still-running job")
	}
	s.click("process-stop")
	managedID, _, _ := strings.Cut(strings.TrimPrefix(s.text("process-stop-job"), "Managed process: "), " (PID ")
	if managedID == "" || !strings.Contains(s.text("process-stop-session"), "Manage the test job") || !strings.Contains(s.accessible(), "escalates to KILL") {
		t.Fatal("confirmation did not identify the target and escalation policy:", s.accessible())
	}
	if u.Focused() != "process-stop-cancel" {
		t.Fatalf("confirmation default focus = %q, want Cancel", u.Focused())
	}
	s.click("process-stop-cancel")
	if !u.Visible("process-stop") || u.Visible("process-stop-confirm") {
		t.Fatal("Cancel did not return to the running job")
	}
	if _, err := os.Stat(filepath.Join(root, "term-received")); !os.IsNotExist(err) {
		t.Fatalf("Cancel signaled the job: %v", err)
	}

	// Keep failure cleanup from waiting for the harness's five-second escalation.
	t.Cleanup(func() { releaseControlledJob(t, root, "allow-stop") })
	s.click("process-stop")
	s.click("process-stop-confirm")
	waitForFrame(t, s, func() bool {
		_, err := os.Stat(filepath.Join(root, "term-received"))
		return err == nil
	})
	if got := s.text("process-control-status"); got != "Stopping…" {
		t.Fatalf("view did not remain usable while waiting for TERM: %q", got)
	}
	s.click("close-session")
	if u.Visible("close-confirm") || !strings.Contains(s.text("state"), "process") {
		t.Fatal("owning session was not protected while stop was pending:", s.accessible())
	}
	s.click("new")
	if u.Visible("process-stop") || u.Visible("process-restart-draft") {
		t.Fatal("actions leaked into a session with no managed jobs")
	}
	selectSidebarRow(t, s, 0)
	if got := s.text("process-control-status"); got != "Stopping…" {
		t.Fatalf("pending state lost after tab switch: %q", got)
	}
	releaseControlledJob(t, root, "allow-stop")
	waitForFrame(t, s, func() bool {
		return s.text("process-control-status") == "Process has exited." && strings.Contains(s.accessible(), "stderr  final shutdown line")
	})
	if u.Visible("process-stop") {
		t.Fatal("stop remained available after the job exited")
	}
	calls := job.calls.Load()
	s.click("process-restart-draft")
	draft := s.text("draft")
	if !strings.Contains(draft, managedID) || !strings.Contains(draft, "Do not run anything until I explicitly approve") ||
		strings.Contains(draft, "fixture-private-launch-argument") || strings.Contains(draft, root) {
		t.Fatalf("restart draft did not preserve the review boundary: %q", draft)
	}
	if job.calls.Load() != calls || s.text("state") != "ready" {
		t.Fatal("drafting the request submitted a turn")
	}
	u.TextInput("Personal note")
	s.frames(2)
	draft = s.text("draft")
	s.click("process-restart-draft")
	if s.text("draft") != draft || s.text("process-control-status") != "Composer already has a draft." {
		t.Fatal("restart draft replaced existing composer contents")
	}
}

func selectSidebarRow(t *testing.T, s *screen, row int) {
	t.Helper()
	u := s.v.UI
	b, ok := u.Bounds("sessions")
	if !ok {
		t.Fatal("session list is missing")
	}
	x, y := b.X+16, b.Y+float64(row*56)+15
	u.PointerDown(x, y)
	u.PointerUp(x, y)
	s.frames(3)
}

func TestProcessStopRejectsExitedTarget(t *testing.T) {
	s, root, _ := openControlledJob(t)
	s.click("process-stop")
	releaseControlledJob(t, root, "exit-naturally")
	waitForFrame(t, s, func() bool { return strings.Contains(s.text("inspect-heading"), "exit 0") })
	s.click("process-stop-confirm")
	if s.v.UI.Visible("process-stop-confirm") || !strings.HasPrefix(s.text("process-control-status"), "Stop not sent:") {
		t.Fatal("confirmation acted on a job that exited while the dialog was open")
	}
	if _, err := os.Stat(filepath.Join(root, "term-received")); !os.IsNotExist(err) {
		t.Fatalf("stale confirmation delivered TERM: %v", err)
	}
}
