package session

import (
	"encoding/json"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// Cost is the provider-reported subtotal, never a locally priced estimate.
// Mixed means amounts in different currencies were observed and no combined
// monetary value is available. A reported zero is distinct from no evidence.
type Cost struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	Reported bool    `json:"reported"`
	Partial  bool    `json:"partial"`
	Mixed    bool    `json:"mixed"`
}

// Cost returns the cached session subtotal on the UI thread.
func (t *Thread) Cost() Cost {
	c := t.usage.cost
	if len(c.Amounts) > 1 {
		return Cost{Mixed: true, Reported: true, Partial: c.Partial}
	}
	for currency, amount := range c.Amounts {
		return Cost{Reported: true, Partial: c.Partial, Currency: currency, Amount: amount}
	}
	return Cost{Partial: c.Partial}
}

// Costs returns independent subtotals in currency order. No exchange rates or
// inferred prices are applied to the reported amounts.
func (t *Thread) Costs() []Cost {
	c := t.usage.cost
	out := make([]Cost, 0, len(c.Amounts))
	for _, currency := range slices.Sorted(maps.Keys(c.Amounts)) {
		out = append(out, Cost{Currency: currency, Amount: c.Amounts[currency], Reported: true, Partial: c.Partial})
	}
	return out
}

type reportedCharges struct {
	Amounts map[string]float64 `json:"amounts,omitempty"`
	Partial bool               `json:"partial,omitempty"`
}

// A currency is an opaque identifier, not a display string from the provider.
// Do not persist arbitrary metadata, source identifiers or error bodies.
func validCurrency(currency string) bool {
	if len(currency) == 0 || len(currency) > 16 {
		return false
	}
	for _, c := range currency {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func (c *reportedCharges) observe(execution *llm.ExecutionObservation) {
	if execution == nil || !execution.ReportedCost.Reported {
		c.Partial = true
		return
	}
	report := execution.ReportedCost
	currency := string(report.Currency)
	if !validCurrency(currency) || report.Amount < 0 || math.IsNaN(report.Amount) || math.IsInf(report.Amount, 0) {
		c.Partial = true
		return
	}
	old, known := c.Amounts[currency]
	if (!known && len(c.Amounts) >= 32) || math.IsInf(old+report.Amount, 0) {
		c.Partial = true
		return
	}
	// Older snapshots may still be in the UI queue. Publish immutable maps.
	if c.Amounts == nil {
		c.Amounts = make(map[string]float64)
	} else {
		c.Amounts = maps.Clone(c.Amounts)
	}
	c.Amounts[currency] = old + report.Amount
	c.Partial = c.Partial || !report.CoverageKnown
}

// Keep the shared engine fields at the top level. The desktop extension
// preserves evidence not expressible by the legacy input+output sum, without
// putting reported charges in the engine's estimated USD cost fields.
type savedUsage struct {
	engine.SessionUsageSnapshot
	Desktop *desktopEvidence `json:"desktop_usage_v1,omitempty"`
}

type desktopEvidence struct {
	Total          int             `json:"total"`
	Reported       bool            `json:"reported"`
	Partial        bool            `json:"partial"`
	HistoryMissing bool            `json:"history_missing"`
	Cost           reportedCharges `json:"cost"`
}

// The runner saves before the UI necessarily drains its event queue. Own one
// cumulative meter on the feed, shared by child and root callbacks. Saving
// serializes a snapshot, never applies a delta, so a failed write can't count
// the same calls twice. No transient context samples or notices go to disk.
type usageMeter struct {
	mu       sync.Mutex
	snapshot engine.SessionUsageSnapshot
	evidence desktopEvidence
	sequence uint64
	root     usageTarget
	targets  map[string]usageTarget
}

type settledTotals struct {
	sequence uint64
	input    int
	output   int
	cached   int
	desktopEvidence
}

type usageTarget struct{ provider, model string }

func (m *usageMeter) begin(target engine.RunTarget) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.root = usageTarget{target.Spec.Name, target.Model}
	m.targets = make(map[string]usageTarget)
}

func (m *usageMeter) start(e runner.ConversationStarted) {
	m.mu.Lock()
	defer m.mu.Unlock()
	target := usageTarget{e.Provider, e.Model}
	if e.Depth == 0 && target.provider == "" {
		target = m.root
	}
	m.targets[string(e.TaskID)] = target
}

// Target diagnostics count terminal tasks, not individual retries. They are
// attribution only: never add TotalUsage a second time to the session total.
func (m *usageMeter) finish(e runner.ConversationEnded) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := string(e.TaskID)
	target := m.targets[id]
	delete(m.targets, id)
	if e.Depth == 0 {
		m.snapshot.Turns++
	} else if e.Reason == runner.TerminalCompleted {
		m.snapshot.NestedCompleted++
	} else {
		m.snapshot.NestedFailed++
	}
	m.diagnostics(target, e.TotalUsage, e.Depth == 0, false)
}

func (m *usageMeter) compactor(e runner.CompactionSettled) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.diagnostics(usageTarget{e.Inference.Provider, e.Inference.Model}, e.Inference.Usage, false, true)
}

func (m *usageMeter) diagnostics(target usageTarget, usage *llm.Usage, root, compactor bool) {
	s := &m.snapshot
	i := 0
	for ; i < len(s.CacheTargets); i++ {
		v := s.CacheTargets[i]
		if v.Provider == target.provider && v.Model == target.model && v.BillingClass == "metered" {
			break
		}
	}
	if i == len(s.CacheTargets) {
		s.CacheTargets = append(s.CacheTargets, engine.CacheTargetDiagnostics{Provider: target.provider, Model: target.model, BillingClass: "metered"})
	}
	d := s.CacheTargets[i]
	if usage != nil && !canAddUsage(&engine.SessionUsageSnapshot{In: d.PromptTokens, Out: d.CompletionTokens}, 0, *usage) {
		usage = nil
	}
	d.Observe(usage, root, compactor)
	// Reported amounts are not rate-card estimates. Don't imply a known
	// base rate or use an earlier task's prices for a new request.
	if usage != nil {
		if usage.PromptTokens > usage.CachedTokens+usage.CacheCreationTokens || usage.CompletionTokens > 0 {
			d.BaseRateUnknownTasks++
			s.UnpricedTasks++
		}
		if usage.CachedTokens > 0 {
			d.CacheReadRateUnknownTasks++
		}
		if usage.CacheCreationTokens > 0 {
			d.CacheWriteRateUnknownTasks++
			s.UnpricedCacheWriteTasks++
		}
	}
	s.CacheTargets[i] = d
}

func (m *usageMeter) encode() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return json.Marshal(savedUsage{SessionUsageSnapshot: m.snapshot, Desktop: &m.evidence})
}

func (m *usageMeter) observe(tokens *llm.Usage, execution *llm.ExecutionObservation, parent bool) settledTotals {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sequence++
	s, e := &m.snapshot, &m.evidence
	e.Cost.observe(execution)
	if tokens == nil || !canAddUsage(s, e.Total, *tokens) {
		e.Partial = true
	} else {
		e.Reported = true
		e.Total += tokens.TotalTokens
		s.In += tokens.PromptTokens
		s.Out += tokens.CompletionTokens
		s.Cached += tokens.CachedTokens
		s.CacheCreationTokens += tokens.CacheCreationTokens
		s.CacheCreation5mTokens += tokens.CacheCreation5mTokens
		s.CacheCreation1hTokens += tokens.CacheCreation1hTokens
		if parent {
			s.InParent += tokens.PromptTokens
			s.OutParent += tokens.CompletionTokens
			s.CachedParent += tokens.CachedTokens
			s.CacheCreationTokensParent += tokens.CacheCreationTokens
			s.CacheCreation5mTokensParent += tokens.CacheCreation5mTokens
			s.CacheCreation1hTokensParent += tokens.CacheCreation1hTokens
		}
	}
	return settledTotals{m.sequence, s.In, s.Out, s.Cached, *e}
}

func canAddUsage(s *engine.SessionUsageSnapshot, total int, u llm.Usage) bool {
	available := math.MaxInt - s.In - s.Out
	return u.PromptTokens >= 0 && u.PromptTokens <= available && u.CompletionTokens >= 0 && u.CompletionTokens <= available-u.PromptTokens &&
		u.TotalTokens >= 0 && u.TotalTokens <= math.MaxInt-total && u.CachedTokens >= 0 && u.CachedTokens <= u.PromptTokens &&
		u.CacheCreationTokens >= 0 && u.CacheCreationTokens <= u.PromptTokens-u.CachedTokens &&
		u.CacheCreation5mTokens >= 0 && u.CacheCreation5mTokens <= u.CacheCreationTokens &&
		u.CacheCreation1hTokens >= 0 && u.CacheCreation1hTokens <= u.CacheCreationTokens-u.CacheCreation5mTokens
}
