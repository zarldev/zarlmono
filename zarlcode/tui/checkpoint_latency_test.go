package tui_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestBeforeSaveBudgetAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hold    time.Duration
		expired bool
	}{
		{"longer than draft budget", 3 * time.Second, false},
		{"stalled writer", engine.MaxTurnSaveTime + time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newBeforeFixture(t)
				var calls atomic.Int32
				f.provider.check = func(context.Context) { calls.Add(1) }
				f.ui.SetStartupReady(true)
				f.ui.Update(tea.WindowSizeMsg{Width: 120, Height: 42})
				if tc.expired {
					settleRewindTurn(t, f, "previous successful turn")
					calls.Store(0)
				}
				cmd := f.ui.Submit("keep submitted text")
				conn, err := f.store.DB().Conn(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				var wg sync.WaitGroup
				wg.Go(func() { runBeforeCommands(cmd) })
				synctest.Wait()
				f.ui.Update(tea.PasteMsg{Content: "newer draft"})
				time.Sleep(tc.hold)
				synctest.Wait()
				if calls.Load() != 0 {
					t.Error("provider started without a commit")
				}
				if !tc.expired && !strings.Contains(f.ui.View().Content, "Waiting for database writer") {
					t.Error("missing writer wait progress")
				}
				if err := conn.Close(); err != nil {
					t.Fatal(err)
				}
				wg.Wait()
				f.applyEvents()
				p := f.ui.PerformanceDiagnostics()
				if p.BeforeSaveFailed != tc.expired || p.BeforeSaveDuration <= 0 || p.BeforeSaveBudget <= 2*time.Second || p.BeforeSaveBudget > engine.MaxTurnSaveTime {
					t.Fatalf("save=%s budget=%s failed=%t", p.BeforeSaveDuration, p.BeforeSaveBudget, p.BeforeSaveFailed)
				}
				if wait := p.BeforeCheckpoint.WriterWait; wait <= 0 || wait >= p.BeforeSaveBudget {
					t.Fatalf("wait %s not isolated from total budget %s", wait, p.BeforeSaveBudget)
				}
				if tc.expired {
					if p.TaskID != "" || p.Settled || p.Attempts != 0 {
						t.Fatal("failed save inherited the previous task's performance")
					}
					if calls.Load() != 0 || !strings.Contains(f.ui.ToastText(), "timed out waiting for the session database") || f.ui.ComposerText() != "keep submitted text\n\nnewer draft" {
						t.Fatalf("calls=%d toast=%q draft=%q", calls.Load(), f.ui.ToastText(), f.ui.ComposerText())
					}
					settleRewindTurn(t, f, f.ui.ComposerText())
				}
				if calls.Load() != 1 {
					t.Fatalf("provider dispatch count: %d", calls.Load())
				}
			})
		})
	}
}

// A compact visible transcript can have a much longer durable replay prefix.
// Exercise both page boundaries and out-of-line payloads through real dispatch.
func TestBeforeLongReplayRestart(t *testing.T) {
	ctx := t.Context()
	f := newBeforeFixture(t)
	var calls atomic.Int32
	f.provider.check = func(context.Context) { calls.Add(1) }
	settleRewindTurn(t, f, "first")
	id := f.ui.SessionIdentity()
	messages := make([][]byte, 257)
	for i := range messages {
		payload := strings.Repeat("x", 8192+i)
		data, err := runner.MarshalReplayMessage(runner.ReplayMessage{Message: llm.Message{Role: llm.RoleUser, Content: payload}})
		if err != nil {
			t.Fatal(err)
		}
		messages[i] = data
	}
	if err := f.store.AppendSessionReplay(ctx, id, messages); err != nil {
		t.Fatal(err)
	}
	settleRewindTurn(t, f, "second")
	if stats := f.ui.PerformanceDiagnostics().BeforeCheckpoint; stats.ReplayLinks < 257 || stats.ReplayBytes < 257*8192 {
		t.Fatalf("missing replay verification statistics: %+v", stats)
	}
	if err := f.ui.CloseSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
	if checkpoints, err := f.store.ListSessionCheckpoints(ctx, id); err != nil || len(checkpoints) != 2 {
		t.Fatalf("durable checkpoints=%d: %v", len(checkpoints), err)
	}
	settings := engine.NewSettings(f.store, nil, nil, f.ws.Root())
	settings.Registry = nil
	f.ui = tui.New()
	f.ui.SetSettings(settings)
	f.ui.SetLiveRunner(f.live)
	f.ui.SetLiveEventSink(f.sink)
	if err := f.ui.ResumeLatestSavedSession(ctx); err != nil {
		t.Fatal(err)
	}
	settleRewindTurn(t, f, "after restart")
	if f.ui.SessionIdentity() != id || calls.Load() != 3 {
		t.Fatalf("session=%q, provider calls=%d", f.ui.SessionIdentity(), calls.Load())
	}
	if err := f.ui.CloseSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestTerminalCloseDoesNotRepeatFinalWrite(t *testing.T) {
	f := newBeforeFixture(t)
	f.provider.check = func(context.Context) {}
	settleRewindTurn(t, f, "first")
	ctx := t.Context()
	if err := f.ui.CloseSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.DB().ExecContext(ctx, `CREATE TRIGGER refuse_duplicate BEFORE UPDATE ON sessions BEGIN SELECT RAISE(ABORT, 'duplicate save'); END`); err != nil {
		t.Fatal(err)
	}
	if err := f.ui.CloseSessionPersistence(ctx); err != nil {
		t.Fatalf("lifecycle closer repeated terminal write: %v", err)
	}
}
