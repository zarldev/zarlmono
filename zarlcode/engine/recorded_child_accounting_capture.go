package engine

import (
	"bytes"
	"fmt"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
	"github.com/zarldev/zarlmono/zkit/db"
)

func (c *recordedTurnCapture) settleChild(event runner.ProviderAttemptSettled, provider, model string) {
	c.buffer.mu.Lock()
	defer c.buffer.mu.Unlock()
	if c.firstReceipt == "" {
		c.buffer.accountingErr = fmt.Errorf("record child provider accounting anchor: %w", ErrInvalidRecordedChildProviderAccounting)
		return
	}
	record := RecordedChildProviderAccounting{
		OwnerRequestBatchID: c.firstReceipt, ChildTaskID: string(event.TaskID), Attempt: event.Attempt,
		Provider: provider, Model: model, Usage: event.Usage, PricingUsage: event.PricingUsage, RateCard: event.RateCard,
	}
	if event.Execution != nil {
		cost := event.Execution.ReportedCost
		cost.Source = ""
		record.ReportedCost = &cost
	}
	record = record.Clone()
	if record.RateCard != nil && record.PricingUsage != nil {
		estimate := backends.EstimatePrice(*record.RateCard, *record.PricingUsage)
		record.ConfiguredEstimate = &estimate
	}
	data, err := EncodeRecordedChildProviderAccounting(record)
	if err != nil {
		c.buffer.accountingErr = fmt.Errorf("encode recorded child provider accounting: %w", err)
		return
	}
	c.buffer.children = append(c.buffer.children, db.SessionChildProviderAccounting{
		OwnerRequestBatchID: record.OwnerRequestBatchID, ChildTaskID: record.ChildTaskID, Attempt: record.Attempt, Version: 1, PayloadJSON: data,
	})
}

func (buffer *sessionHistoryBuffer) acknowledgeChildAccountingLocked(children []db.SessionChildProviderAccounting) {
	type childKey struct {
		task    string
		attempt int
	}
	included := make(map[childKey]db.SessionChildProviderAccounting, len(children))
	for _, row := range children {
		included[childKey{row.ChildTaskID, row.Attempt}] = row
	}
	pending := buffer.children[:0]
	for _, row := range buffer.children {
		committed, ok := included[childKey{row.ChildTaskID, row.Attempt}]
		if !ok || committed.OwnerRequestBatchID != row.OwnerRequestBatchID || committed.Version != row.Version || !bytes.Equal(committed.PayloadJSON, row.PayloadJSON) {
			pending = append(pending, row)
		}
	}
	clear(buffer.children[len(pending):])
	buffer.children = pending
}
