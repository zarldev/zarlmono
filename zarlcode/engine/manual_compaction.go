package engine

import (
	"context"
	"fmt"

	agentcompact "github.com/zarldev/zarlmono/zkit/agent/compact"
	"github.com/zarldev/zarlmono/zkit/agent/inference"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/db"
)

// ManualSettlement owns the events for one reserved operation. The caller
// applies them once, including incurred usage on failure, before snapshotting.
type ManualSettlement struct {
	Result  ManualCompactionResult
	Settled *runner.CompactionSettled
	Applied *runner.CompactionApplied
}

type manualEvents struct {
	runner.NopSink
	ManualSettlement
}

func (s *manualEvents) OnCompactionSettled(_ context.Context, event runner.CompactionSettled) {
	event.Inference = event.Inference.Clone()
	s.Settled = &event
}

func (s *manualEvents) OnCompactionApplied(_ context.Context, event runner.CompactionApplied) {
	s.Applied = &event
}

// CompactSession keeps admission reserved through the caller's save. An empty
// session ID selects unrecorded execution. No events also go to the live pump.
func (r *RuntimeReservation) CompactSession(ctx context.Context, sessionID string) (ManualSettlement, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.active || !r.dispatchOnly || r.queuedID != 0 {
		return ManualSettlement{}, ErrRuntimeBusy
	}
	var auxiliary auxiliaryProviderFactory
	if sessionID != "" {
		auxiliary = r.owner.manualAccounting(sessionID)
	}
	var events manualEvents
	result, err := r.owner.compactAdmitted(ctx, &events, auxiliary)
	events.Result = result
	return events.ManualSettlement, err
}

func (l *LiveRunner) compactAdmitted(ctx context.Context, sink runner.EventSink, auxiliary auxiliaryProviderFactory) (ManualCompactionResult, error) {
	target := l.RunTarget()
	helper := helperTarget(target.Provider, target.Spec.Name, target.Model)
	window := target.Window
	if window <= 0 {
		window = LiveContextWindow
	}
	engineName := agentcompact.EngineTiered
	if l.settings != nil {
		engineName = l.settings.CompactEngine(ctx)
		helper, _ = l.settings.resolveCompactor(ctx, helper)
	}
	compactor := buildScopedCompactor(engineName, window, helper, l, l.ws.Root(), inference.Scope{}, auxiliary)
	return l.context.compactNow(ctx, compactor, sink)
}

func (l *LiveRunner) manualAccounting(sessionID string) auxiliaryProviderFactory {
	buffer := l.historyBuffer(sessionID)
	return newAuxiliaryProviderFactory(func(id string, purpose AuxiliaryAccountingPurpose, target auxiliaryTarget, observation inference.Observation) {
		record := RecordedSessionManualAccounting{
			SessionID: sessionID, InvocationID: id, Purpose: purpose, StreamOutcome: observation.Outcome,
			Provider: target.providerLabel, Model: target.model, Usage: observation.Usage, PricingUsage: observation.PricingUsage,
		}
		if observation.Execution != nil {
			cost := observation.Execution.ReportedCost
			cost.Source = ""
			record.ReportedCost = &cost
		}
		data, err := EncodeRecordedSessionManualAccounting(record)
		buffer.mu.Lock()
		defer buffer.mu.Unlock()
		if err != nil {
			buffer.accountingErr = fmt.Errorf("encode recorded manual accounting: %w", err)
			return
		}
		buffer.manual = append(buffer.manual, db.SessionManualProviderAccounting{InvocationID: id, Version: 1, PayloadJSON: data})
	})
}
