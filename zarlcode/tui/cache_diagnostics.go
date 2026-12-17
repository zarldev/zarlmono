package tui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

const (
	cacheDiagnosticsVersion = 1
	costAccountingVersion   = 1
)

const (
	billingClassMetered      = "metered"
	billingClassLocal        = "local"
	billingClassSubscription = "subscription"
)

// CacheTargetDiagnostics is an immutable snapshot of terminal usage attributed
// to one physical provider/model and billing class. KnownCostUSD is a base-rate
// estimate containing only fresh input/output components whose rates are known;
// cache charges and prompt-length tiers may make the estimate incomplete.
type CacheTargetDiagnostics = engine.CacheTargetDiagnostics

type cacheTargetKey struct {
	provider, model, billingClass string
}

func (p usagePrice) billingClass() string {
	switch {
	case p.local:
		return billingClassLocal
	case p.subscription:
		return billingClassSubscription
	default:
		return billingClassMetered
	}
}

func (s *RunState) foldCacheTarget(price usagePrice, u *llm.Usage, root, compactor bool) {
	if s.cacheTargets == nil {
		s.cacheTargets = make(map[cacheTargetKey]CacheTargetDiagnostics)
	}
	key := cacheTargetKey{provider: price.provider, model: price.model, billingClass: price.billingClass()}
	d := s.cacheTargets[key]
	d.Provider, d.Model, d.BillingClass = key.provider, key.model, key.billingClass
	d.Observe(u, root, compactor)
	if u == nil {
		s.cacheTargets[key] = d
		return
	}
	if price.metered {
		if price.missingBaseRate(u) {
			d.BaseRateUnknownTasks++
		}
		d.KnownCostUSD += price.cost(u.PromptTokens, u.CachedTokens, u.CacheCreationTokens, u.CompletionTokens)
		if price.tierSensitive && (u.PromptTokens > 0 || u.CompletionTokens > 0) {
			d.PricingTierUnknownTasks++
		}
		if u.CachedTokens > 0 {
			d.CacheReadRateUnknownTasks++
		}
		if u.CacheCreationTokens > 0 {
			d.CacheWriteRateUnknownTasks++
		}
	}
	s.cacheTargets[key] = d
}

// promptTierSensitive identifies models whose static base rates can be adjusted
// by per-request prompt length. Terminal aggregation lacks the per-request
// boundaries needed to reconstruct those tiers exactly.
func promptTierSensitive(model string) bool {
	switch strings.ToLower(model) {
	case "gpt-6.3-astra", "gpt-6.1-sol", "gpt-6-astra", "gpt-6-sol", "gpt-6-luna":
		return true
	default:
		return false
	}
}

func cloneCacheTargets(in []CacheTargetDiagnostics) []CacheTargetDiagnostics {
	if len(in) == 0 {
		return nil
	}
	return slices.Clone(in)
}

func sortedCacheTargets(in map[cacheTargetKey]CacheTargetDiagnostics) []CacheTargetDiagnostics {
	if len(in) == 0 {
		return nil
	}
	out := make([]CacheTargetDiagnostics, 0, len(in))
	for _, d := range in {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b CacheTargetDiagnostics) int {
		if n := cmp.Compare(a.Provider, b.Provider); n != 0 {
			return n
		}
		if n := cmp.Compare(a.Model, b.Model); n != 0 {
			return n
		}
		return cmp.Compare(a.BillingClass, b.BillingClass)
	})
	return out
}

func cacheTargetMap(in []CacheTargetDiagnostics) map[cacheTargetKey]CacheTargetDiagnostics {
	if len(in) == 0 {
		return nil
	}
	out := make(map[cacheTargetKey]CacheTargetDiagnostics, len(in))
	for _, d := range in {
		key := cacheTargetKey{provider: d.Provider, model: d.Model, billingClass: d.BillingClass}
		out[key] = d
	}
	return out
}
