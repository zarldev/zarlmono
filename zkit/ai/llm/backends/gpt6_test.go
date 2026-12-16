package backends_test

import (
	"math"
	"slices"
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
)

func TestGPT6SolLunaRegistryMetadata(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		model         string
		input, output float64
	}{
		{"gpt-6.1-sol", 0.002, 0.010},
		{"gpt-6-sol", 0.002, 0.010},
		{"gpt-6-luna", 0.0001, 0.0005},
	} {
		t.Run(tc.model, func(t *testing.T) {
			t.Parallel()
			reg := newModelInfoRegistry()
			for _, provider := range []string{"openai", "openai-codex"} {
				def, ok := backends.Builtin(provider)
				if !ok || !slices.Contains(def.SeedModels, tc.model) {
					t.Fatalf("%s seed missing %s", provider, tc.model)
				}
				if got := reg.ContextWindow(provider, tc.model); got != 1_050_000 {
					t.Fatalf("%s context = %d", provider, got)
				}
				caps := reg.Capabilities(provider, tc.model)
				if !caps.SupportsVision || !caps.SupportsThinking || !caps.SupportsTools || caps.SupportsVideo {
					t.Fatalf("%s capabilities = %+v", provider, caps)
				}
			}
			for _, tokens := range []int{272000, 272001} {
				in, out := tc.input, tc.output
				if tokens > 272000 {
					in *= 2
					out *= 1.5
				}
				usage := llm.Usage{PromptTokens: tokens, CompletionTokens: 1000}
				est, ok := reg.EstimateCost(t.Context(), "openai", tc.model, usage)
				wantIn := float64(tokens) / 1000 * in
				if !ok || est.Incomplete || math.Abs(est.InputUSD-wantIn) > 1e-12 || math.Abs(est.OutputUSD-out) > 1e-12 || math.Abs(est.TotalUSD-wantIn-out) > 1e-12 {
					t.Fatalf("API estimate at %d = %+v (%v)", tokens, est, ok)
				}
				usage.CachedTokens = 100
				est, ok = reg.EstimateCost(t.Context(), "openai", tc.model, usage)
				if !ok || !est.Incomplete || est.Reason != "cached_token_discount_unknown" {
					t.Fatalf("cache estimate must remain incomplete: %+v (%v)", est, ok)
				}
				if _, ok := reg.EstimateCost(t.Context(), "openai-codex", tc.model, usage); ok {
					t.Fatal("Codex subscription must not inherit API token billing")
				}
			}
			if err := reg.UpsertProvider(t.Context(), backends.ProviderDefinition{
				Name: "private-openai", DisplayName: "Private OpenAI", AdapterType: backends.AdapterTypes.OPENAICOMPATIBLE,
				BaseURL: "http://localhost:8080", DefaultModel: tc.model, Enabled: true,
				InputCostPerMTok: 10, OutputCostPerMTok: 30,
			}); err != nil {
				t.Fatal(err)
			}
			in, out, ok := reg.ResolveCostForPrompt(t.Context(), "private-openai", tc.model, 272001)
			if !ok || in != 0.010 || out != 0.030 {
				t.Fatalf("explicit private rates changed: %g/%g (%v)", in, out, ok)
			}
		})
	}
}

func TestAstraContextWindows(t *testing.T) {
	t.Parallel()
	reg := newModelInfoRegistry()
	for _, provider := range []string{"openai", "openai-codex"} {
		for _, model := range []string{"gpt-6-astra", "gpt-6.2-astra", "gpt-6.3-astra"} {
			t.Run(provider+"/"+model, func(t *testing.T) {
				t.Parallel()
				if got := reg.ContextWindow(provider, model); got != 1_050_000 {
					t.Fatalf("startup window = %d, want 1050000", got)
				}
				if got := reg.ResolveContextWindowCached(provider, model); got != 1_050_000 {
					t.Fatalf("cached window = %d, want 1050000", got)
				}
			})
		}
	}
}

func TestGPT63AstraRegistry(t *testing.T) {
	t.Parallel()
	const model = "gpt-6.3-astra"
	for _, provider := range []string{"openai", "openai-codex"} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			reg := newModelInfoRegistry()
			def, ok := backends.Builtin(provider)
			if !ok || !slices.Contains(def.SeedModels, model) {
				t.Fatalf("expected %s to be selectable", model)
			}
			if wantDefault := provider == "openai-codex"; (def.DefaultModel == model) != wantDefault {
				t.Fatalf("default model = %q, want %s as default only for openai-codex", def.DefaultModel, model)
			}
			caps := reg.Capabilities(provider, model)
			if !caps.SupportsVision || !caps.SupportsThinking || !caps.SupportsTools || caps.SupportsVideo {
				t.Fatalf("capabilities = %+v", caps)
			}
		})
	}
	for _, tc := range []struct {
		name          string
		tokens        int
		input, output float64
	}{
		{"standard", 272_000, 271*0.008 + 0.0004, 0.040},
		{"long", 272_001, 271.001*0.016 + 0.0008, 0.060},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := newModelInfoRegistry()
			usage := llm.Usage{PromptTokens: tc.tokens, CachedTokens: 1000, CompletionTokens: 1000}
			est, ok := reg.EstimateCost(t.Context(), "openai", model, usage)
			if !ok || est.Incomplete || math.Abs(est.InputUSD-tc.input) > 1e-12 || math.Abs(est.OutputUSD-tc.output) > 1e-12 || math.Abs(est.TotalUSD-tc.input-tc.output) > 1e-12 {
				t.Fatalf("API estimate = %+v (%v)", est, ok)
			}
			if _, ok := reg.EstimateCost(t.Context(), "openai-codex", model, usage); ok {
				t.Fatal("Codex subscription inherited API billing")
			}
		})
	}
	t.Run("unpriced cache writes", func(t *testing.T) {
		t.Parallel()
		reg := newModelInfoRegistry()
		usage := llm.Usage{PromptTokens: 3000, CachedTokens: 1000, CacheCreationTokens: 1000}
		est, ok := reg.EstimateCost(t.Context(), "openai", model, usage)
		if !ok || !est.Incomplete || est.Reason != "cache_write_pricing_unknown" || math.Abs(est.InputUSD-0.0084) > 1e-12 {
			t.Fatalf("cache write estimate = %+v (%v)", est, ok)
		}
	})
	t.Run("explicit rates do not imply cache pricing", func(t *testing.T) {
		t.Parallel()
		def, _ := backends.Builtin("openai")
		def.InputCostPerMTok, def.OutputCostPerMTok = 8, 40
		override := backends.NewRegistry(backends.WithProviderDefinitions([]backends.ProviderDefinition{def}))
		usage := llm.Usage{PromptTokens: 2000, CachedTokens: 1000}
		est, ok := override.EstimateCost(t.Context(), "openai", model, usage)
		if !ok || !est.Incomplete || est.Reason != "cached_token_discount_unknown" || est.InputUSD != 0.008 {
			t.Fatalf("explicit rate estimate = %+v (%v)", est, ok)
		}
	})
}
