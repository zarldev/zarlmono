package engine

import (
	"time"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// SessionUsageSnapshot is the session rollup stored alongside canonical history.
type SessionUsageSnapshot struct {
	Turns                       int `json:"turns"`
	ToolCalls                   int `json:"tool_calls"`
	In                          int `json:"in"`
	Out                         int `json:"out"`
	Cached                      int `json:"cached"`
	CacheCreationTokens         int `json:"cache_creation_tokens,omitempty"`
	CacheCreation5mTokens       int `json:"cache_creation_5m_tokens,omitempty"`
	CacheCreation1hTokens       int `json:"cache_creation_1h_tokens,omitempty"`
	InParent                    int `json:"in_parent"`
	OutParent                   int `json:"out_parent"`
	CachedParent                int `json:"cached_parent"`
	CacheCreationTokensParent   int `json:"cache_creation_tokens_parent,omitempty"`
	CacheCreation5mTokensParent int `json:"cache_creation_5m_tokens_parent,omitempty"`
	CacheCreation1hTokensParent int `json:"cache_creation_1h_tokens_parent,omitempty"`
	// Zero indicates legacy or mixed history without complete TTL details.
	CacheDetailsVersion int `json:"cache_details_version,omitempty"`
	// Zero indicates legacy unversioned costs, not current base-rate estimates.
	CostAccountingVersion int     `json:"cost_accounting_version,omitempty"`
	CostUSD               float64 `json:"cost_usd,omitempty"`
	CostParentUSD         float64 `json:"cost_parent_usd,omitempty"`
	// CacheSavedUSD is retained only for decoding old snapshots.
	CacheSavedUSD           float64                  `json:"cache_saved_usd,omitempty"`
	LegacyCostUSD           float64                  `json:"legacy_cost_usd,omitempty"`
	LegacyCostParentUSD     float64                  `json:"legacy_cost_parent_usd,omitempty"`
	LegacyCacheSavedUSD     float64                  `json:"legacy_cache_saved_usd,omitempty"`
	NestedCompleted         int                      `json:"nested_completed,omitempty"`
	NestedFailed            int                      `json:"nested_failed,omitempty"`
	NestedDuration          time.Duration            `json:"nested_duration,omitempty"`
	NestedTools             map[string]int           `json:"nested_tools,omitempty"`
	UnpricedTasks           int                      `json:"unpriced_tasks,omitempty"`
	UnpricedCacheWriteTasks int                      `json:"unpriced_cache_write_tasks,omitempty"`
	CacheDiagnosticsVersion int                      `json:"cache_diagnostics_version,omitempty"`
	CacheDiagnosticsLegacy  bool                     `json:"cache_diagnostics_legacy,omitempty"`
	CacheTargets            []CacheTargetDiagnostics `json:"cache_targets,omitempty"`
}

// CacheTargetDiagnostics attributes terminal usage to one physical target.
// KnownCostUSD includes only fresh input/output with known base rates.
type CacheTargetDiagnostics struct {
	Provider                     string  `json:"provider"`
	Model                        string  `json:"model"`
	BillingClass                 string  `json:"billing_class"`
	SettledTasks                 int     `json:"settled_tasks"`
	CompactorCalls               int     `json:"compactor_calls,omitempty"`
	CompactorDurationNanos       int64   `json:"compactor_duration_nanos,omitempty"`
	RootTasks                    int     `json:"root_tasks,omitempty"`
	ChildTasks                   int     `json:"child_tasks,omitempty"`
	MissingUsageTasks            int     `json:"missing_usage_tasks,omitempty"`
	ReportedZeroUsageTasks       int     `json:"reported_zero_usage_tasks,omitempty"`
	PromptTokens                 int     `json:"prompt_tokens,omitempty"`
	CompletionTokens             int     `json:"completion_tokens,omitempty"`
	ReasoningTokens              int     `json:"reasoning_tokens,omitempty"`
	ReasoningReportedSettlements int     `json:"reasoning_reported_settlements,omitempty"`
	CacheReadTokens              int     `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens          int     `json:"cache_creation_tokens,omitempty"`
	CacheCreation5mTokens        int     `json:"cache_creation_5m_tokens,omitempty"`
	CacheCreation1hTokens        int     `json:"cache_creation_1h_tokens,omitempty"`
	CacheCreationUnknownTTL      int     `json:"cache_creation_unknown_ttl,omitempty"`
	CacheReadShare               float64 `json:"cache_read_share,omitempty"`
	CacheReadShareKnown          bool    `json:"cache_read_share_known,omitempty"`
	KnownCostUSD                 float64 `json:"known_cost_usd,omitempty"`
	BaseRateUnknownTasks         int     `json:"base_rate_unknown_tasks,omitempty"`
	PricingTierUnknownTasks      int     `json:"pricing_tier_unknown_tasks,omitempty"`
	CacheReadRateUnknownTasks    int     `json:"cache_read_rate_unknown_tasks,omitempty"`
	CacheWriteRateUnknownTasks   int     `json:"cache_write_rate_unknown_tasks,omitempty"`
}

// Observe counts one terminal task or compactor invocation. Attempt progress
// is not a second billable event. Missing and reported-zero usage differ.
func (d *CacheTargetDiagnostics) Observe(u *llm.Usage, root, compactor bool) {
	if compactor {
		d.CompactorCalls++
	} else {
		d.SettledTasks++
		if root {
			d.RootTasks++
		} else {
			d.ChildTasks++
		}
	}
	if u == nil {
		d.MissingUsageTasks++
		return
	}
	if u.PromptTokens == 0 && u.CompletionTokens == 0 && u.CachedTokens == 0 &&
		u.CacheCreationTokens == 0 && u.CacheCreation5mTokens == 0 && u.CacheCreation1hTokens == 0 {
		d.ReportedZeroUsageTasks++
	}
	d.PromptTokens += u.PromptTokens
	d.CompletionTokens += u.CompletionTokens
	if u.ReasoningTokensReported {
		d.ReasoningTokens += u.ReasoningTokens
		d.ReasoningReportedSettlements++
	}
	d.CacheReadTokens += u.CachedTokens
	d.CacheCreationTokens += u.CacheCreationTokens
	d.CacheCreation5mTokens += u.CacheCreation5mTokens
	d.CacheCreation1hTokens += u.CacheCreation1hTokens
	d.CacheCreationUnknownTTL = max(d.CacheCreationTokens-d.CacheCreation5mTokens-d.CacheCreation1hTokens, 0)
	if d.PromptTokens > 0 {
		d.CacheReadShare = float64(d.CacheReadTokens) / float64(d.PromptTokens)
		d.CacheReadShareKnown = true
	}
}

type usageDelta struct {
	tools                         int
	nestedCompleted, nestedFailed int
	nestedDuration                time.Duration
	nestedTools                   map[string]int
	tasks                         []usageSettlement
}

type usageSettlement struct {
	provider, model string
	root, compactor bool
	usage           *llm.Usage
	duration        time.Duration
}

func (d *usageDelta) settle(event usageSettlement) {
	if event.usage != nil {
		event.usage = new(*event.usage)
	}
	d.tasks = append(d.tasks, event)
}

func (d usageDelta) apply(s *SessionUsageSnapshot, provider, model string) {
	s.ToolCalls += d.tools
	s.NestedCompleted += d.nestedCompleted
	s.NestedFailed += d.nestedFailed
	s.NestedDuration += d.nestedDuration
	if len(d.nestedTools) != 0 && s.NestedTools == nil {
		s.NestedTools = make(map[string]int, len(d.nestedTools))
	}
	for name, count := range d.nestedTools {
		s.NestedTools[name] += count
	}
	for _, settlement := range d.tasks {
		// Ordinary (non-swarm) starts intentionally omit event identity.
		// Only the root may take identity from its reserved execution target.
		if settlement.root && settlement.provider == "" {
			settlement.provider, settlement.model = provider, model
		}
		settlement.apply(s)
	}
}

func (event usageSettlement) apply(s *SessionUsageSnapshot) {
	root := event.root
	if root {
		s.Turns++
	}
	// Without a pricing catalogue the same fallback as the TUI applies.
	// Don't merge these observations into older local or subscription buckets.
	const billingClass = "metered"
	index := -1
	for i, target := range s.CacheTargets {
		if target.Provider == event.provider && target.Model == event.model && target.BillingClass == billingClass {
			index = i
			break
		}
	}
	if index < 0 {
		index = len(s.CacheTargets)
		s.CacheTargets = append(s.CacheTargets, CacheTargetDiagnostics{Provider: event.provider, Model: event.model, BillingClass: billingClass})
	}
	d := s.CacheTargets[index]
	u := event.usage
	d.Observe(u, root, event.compactor)
	d.CompactorDurationNanos += int64(event.duration)
	if u != nil {
		s.In += u.PromptTokens
		s.Out += u.CompletionTokens
		s.Cached += u.CachedTokens
		s.CacheCreationTokens += u.CacheCreationTokens
		s.CacheCreation5mTokens += u.CacheCreation5mTokens
		s.CacheCreation1hTokens += u.CacheCreation1hTokens
		if root {
			s.InParent += u.PromptTokens
			s.OutParent += u.CompletionTokens
			s.CachedParent += u.CachedTokens
			s.CacheCreationTokensParent += u.CacheCreationTokens
			s.CacheCreation5mTokensParent += u.CacheCreation5mTokens
			s.CacheCreation1hTokensParent += u.CacheCreation1hTokens
		}
		// No price catalogue is implied by a provider implementation. Never
		// borrow an old rate or another task's price for the new invocation.
		if d.BillingClass == billingClass {
			if u.PromptTokens > u.CachedTokens+u.CacheCreationTokens || u.CompletionTokens > 0 {
				s.UnpricedTasks++
				d.BaseRateUnknownTasks++
			}
			if u.CacheCreationTokens > 0 {
				s.UnpricedCacheWriteTasks++
				d.CacheWriteRateUnknownTasks++
			}
			if u.CachedTokens > 0 {
				d.CacheReadRateUnknownTasks++
			}
		}
	}
	s.CacheTargets[index] = d
}
