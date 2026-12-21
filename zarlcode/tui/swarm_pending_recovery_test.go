package tui_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/draft"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
	"github.com/zarldev/zarlmono/zkit/db"
)

type swarmRecoveryTransport struct{ calls atomic.Int32 }

func (s *swarmRecoveryTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	_ = request.Body.Close()
	s.calls.Add(1)
	const body = "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
}

func TestSwarmPendingBeforeShutdownRetainsBorrowedAdmission(t *testing.T) {
	for _, mode := range []string{"undelivered", "returned command", "queued behind write", "queued deleted", "flush without stop", "started blocked"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newBeforeFixture(t)
				f.provider.check = func(context.Context) {}
				settleRewindTurn(t, f, "seed exact session")
				transport := &swarmRecoveryTransport{}
				provider := openai.NewProvider("fixture-key", openai.WithModel("saved-model"), openai.WithHTTPClient(&http.Client{Transport: transport}))
				f.live.SetProviderSpec(provider, engine.ProviderSpec{Name: "openai", Model: "saved-model"})
				id := f.ui.SessionIdentity()
				before, err := f.store.ListSessionCheckpoints(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				flushed := false
				t.Cleanup(func() {
					if flushed {
						return
					}
					ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 3*time.Second)
					defer cancel()
					if err := f.ui.FlushSessionPersistence(ctx); err != nil {
						t.Error(err)
					}
				})
				var release func()
				if mode == "queued behind write" || mode == "queued deleted" {
					started, gate, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
					command := f.ui.StartBlockingTranscriptPersist(started, gate, nil)
					release = sync.OnceFunc(func() { close(gate); <-done })
					t.Cleanup(release)
					go func() { defer close(done); command() }()
					<-started
				}
				_ = f.ui.StartSwarm("recover this assignment")
				if !strings.Contains(f.ui.ToastText(), "swarm started") {
					t.Fatal(f.ui.ToastText())
				}
				synctest.Wait()
				f.sink.Drain()
				f.mu.Lock()
				events := f.events
				f.events = nil
				f.mu.Unlock()
				if len(events) == 0 {
					t.Fatal("activation offer not delivered to sink")
				}
				var late tea.Cmd
				if mode != "undelivered" {
					for _, event := range events {
						_, command := f.ui.Update(event)
						if command != nil {
							late = command
						}
					}
				}
				var releaseDB func()
				if mode == "started blocked" {
					if late == nil {
						t.Fatal("no BEFORE command to start")
					}
					connection, err := f.store.DB().Conn(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					done := make(chan struct{})
					releaseDB = sync.OnceFunc(func() { _ = connection.Close(); <-done })
					t.Cleanup(releaseDB)
					go func(command tea.Cmd) { defer close(done); runBeforeCommands(command) }(late)
					late = nil
					synctest.Wait()
				}
				if mode == "queued deleted" {
					f.ui.QueueDeletePersist(id)
				}
				if mode != "flush without stop" {
					_ = f.ui.StopSwarm()
					synctest.Wait()
				}
				if mode != "undelivered" && mode != "queued deleted" {
					if reservation, err := f.live.ReserveRuntime(); !errors.Is(err, engine.ErrRuntimeBusy) {
						if reservation != nil {
							reservation.Release()
						}
						t.Fatal("accepted BEFORE lost borrowed admission before recovery", err)
					}
				}
				if releaseDB != nil {
					fast, stop := context.WithTimeout(t.Context(), time.Millisecond)
					err := f.ui.FlushSessionPersistence(fast)
					stop()
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatal("blocked accepted BEFORE did not retain timeout ownership", err)
					}
					if reservation, err := f.live.ReserveRuntime(); !errors.Is(err, engine.ErrRuntimeBusy) {
						if reservation != nil {
							reservation.Release()
						}
						t.Fatal("flush timeout released borrowed admission", err)
					}
					releaseDB()
				}
				if release != nil {
					release()
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				if err := f.ui.FlushSessionPersistence(ctx); err != nil {
					t.Fatal("shutdown recovery", err)
				}
				flushed = true
				reservation, err := f.live.ReserveRuntime()
				if err != nil {
					t.Fatal("shutdown did not release borrowed admission", err)
				}
				reservation.Release()
				if mode == "undelivered" {
					for _, event := range events {
						f.ui.Update(event) // stale offer must not use the released handle
					}
				} else if late != nil {
					if result := late(); result != nil {
						t.Fatal("late BEFORE command ran after recovery claimed it")
					}
				}
				if transport.calls.Load() != 0 {
					t.Fatal("cancelled/unstarted activation dispatched a model call")
				}
				after, err := f.store.ListSessionCheckpoints(t.Context(), id)
				if mode == "queued deleted" {
					if !errors.Is(err, db.ErrNotFound) {
						t.Fatal("queued deletion did not retire the accepted session", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				want := len(before)
				if mode != "undelivered" {
					want++
				}
				if len(after) != want {
					t.Fatalf("checkpoint count %d, want %d", len(after), want)
				}
				for _, candidate := range after {
					if mode == "undelivered" || candidate.ID == before[0].ID {
						continue
					}
					record, err := f.store.GetSessionCheckpoint(t.Context(), id, candidate.ID)
					if err != nil {
						t.Fatal(err)
					}
					loaded, err := rewind.Load(t.Context(), f.store, record)
					if err != nil {
						t.Fatal(err)
					}
					snapshot, err := loaded.Snapshot()
					if err != nil || snapshot.Boundary.PromptText != "recover this assignment" {
						t.Fatal("recovered checkpoint lost assignment", err)
					}
				}
			})
		})
	}
}

func TestSwarmActivationRejectsSourceConflictBeforeDelivery(t *testing.T) {
	for _, settle := range []bool{false, true} {
		t.Run(map[bool]string{false: "shutdown settles rejection", true: "UI settles rejection"}[settle], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newBeforeFixture(t)
				f.provider.check = func(context.Context) {}
				settleRewindTurn(t, f, "seed exact session")
				transport := &swarmRecoveryTransport{}
				provider := openai.NewProvider("fixture-key", openai.WithModel("saved-model"), openai.WithHTTPClient(&http.Client{Transport: transport}))
				f.live.SetProviderSpec(provider, engine.ProviderSpec{Name: "openai", Model: "saved-model"})
				id := f.ui.SessionIdentity()
				before, err := f.store.ListSessionCheckpoints(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				_ = f.ui.StartSwarm("must not dispatch after conflict")
				if !strings.Contains(f.ui.ToastText(), "swarm started") {
					t.Fatal(f.ui.ToastText())
				}
				synctest.Wait()
				f.sink.Drain()
				f.mu.Lock()
				events := f.events
				f.events = nil
				f.mu.Unlock()
				if len(events) == 0 {
					t.Fatal("activation offer not delivered to sink")
				}
				// A competing write is acknowledged before the held activation is
				// delivered, closing persistence admission after StartSwarm.
				record, err := f.store.GetSession(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				record.PendingJSON, err = draft.Encode("foreign draft")
				if err != nil {
					t.Fatal(err)
				}
				if err := f.store.SaveSessionDraft(t.Context(), record); err != nil {
					t.Fatal(err)
				}
				driveBeforeCommand(f, f.ui.ForceTranscriptPersist())
				if err := f.ui.SaveSession(t.Context()); !errors.Is(err, db.ErrCheckpointConflict) {
					t.Fatalf("source conflict not established: %v", err)
				}
				for _, event := range events {
					_, command := f.ui.Update(event)
					if settle {
						driveBeforeCommand(f, command)
					}
				}
				_ = f.ui.StopSwarm()
				synctest.Wait()
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				if err := f.ui.FlushSessionPersistence(ctx); !errors.Is(err, db.ErrCheckpointConflict) || errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("shutdown must join rejected activation and retain conflict: %v", err)
				}
				reservation, err := f.live.ReserveRuntime()
				if err != nil {
					t.Fatal("rejected activation retained borrowed admission", err)
				}
				reservation.Release()
				if transport.calls.Load() != 0 {
					t.Fatal("conflicting activation dispatched a model call")
				}
				after, err := f.store.ListSessionCheckpoints(t.Context(), id)
				if err != nil || len(after) != len(before) {
					t.Fatalf("rejected activation wrote a BEFORE: checkpoints=%d, want=%d, err=%v", len(after), len(before), err)
				}
			})
		})
	}
}
