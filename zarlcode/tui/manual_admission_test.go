package tui_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
)

func TestManualCompactionAlreadyStaleDoesNotDispatch(t *testing.T) {
	f := manualTUIFixture(t, func(context.Context) { t.Fatal("paid dispatch from stale head") })
	if err := f.store.RenameSession(t.Context(), f.ui.SessionIdentity(), "foreign"); err != nil {
		t.Fatal(err)
	}
	driveBeforeCommand(f, f.ui.CompactNow())
	r, err := f.live.ReserveTurn()
	if err != nil {
		t.Fatalf("stale source retained reservation: %v", err)
	}
	r.Release()
}

func TestManualCompactionDefersSettingsThroughSave(t *testing.T) {
	f := manualTUIFixture(t, func(context.Context) {})
	old := f.live.RunTarget().MaxIter
	if old == 40 {
		t.Fatal("fixture already uses requested limit")
	}
	command := f.ui.CompactNow()
	openSettings(t, f.ui)
	s := engine.NewSettings(f.store, nil, nil, f.ws.Root())
	if err := s.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyMaxIterations, "40"); err != nil {
		t.Fatal(err)
	}
	closeOpenSettings(t, f.ui)
	_, save := f.ui.Update(command())
	if got := f.live.RunTarget().MaxIter; got != old {
		t.Fatalf("settings applied before save: %d -> %d", old, got)
	}
	_ = f.ui.StartSwarm("shared research goal")
	if got := f.ui.ToastText(); !strings.Contains(got, "wait for the current turn to settle before starting a swarm") {
		t.Fatalf("swarm admission: %q", got)
	}
	driveBeforeCommand(f, save)
	if got := f.live.RunTarget().MaxIter; got != 40 {
		t.Fatalf("save ACK did not resume settings: MaxIter=%d", got)
	}
}

type googleManual struct{ manualStream }

func (*googleManual) Name() string { return "google" }

func TestManualCompactionBillingRoute(t *testing.T) {
	for _, route := range []string{"gemini", "google-vertex"} {
		t.Run(route, func(t *testing.T) {
			ctx := t.Context()
			f := manualTUIFixture(t, func(context.Context) { t.Fatal("wrong adapter") })
			p := &googleManual{}
			f.live.SetProviderSpec(p, engine.ProviderSpec{Name: route, Model: "bound-model"})
			if route == "google-vertex" {
				s := engine.NewSettings(f.store, nil, nil, f.ws.Root())
				if err := s.Svc.SetSetting(ctx, prefs.ScopeWorkspace, prefs.KeyCompactProvider, "no-such-route"); err != nil {
					t.Fatal(err)
				}
			}
			// Test the encoded batch directly: this fixture's exact OpenAI head
			// cannot itself be resumed on a Google route.
			reservation, err := f.live.ReserveTurn()
			if err != nil {
				t.Fatal(err)
			}
			defer reservation.Release()
			id := f.ui.SessionIdentity()
			if _, err := reservation.CompactSession(ctx, id); err != nil {
				t.Fatal(err)
			}
			_, batch, err := f.live.RecordedHistoryWithAccountingBatch(id)
			if err != nil || len(batch.Manual) != 1 || p.calls != 1 {
				t.Fatalf("rows=%d calls=%d err=%v", len(batch.Manual), p.calls, err)
			}
			r, err := engine.DecodeRecordedSessionManualAccounting(batch.Manual[0].PayloadJSON)
			if err != nil || r.Provider != route || r.Model != "bound-model" {
				t.Fatalf("recorded route = %q/%q: %v", r.Provider, r.Model, err)
			}
		})
	}
}
