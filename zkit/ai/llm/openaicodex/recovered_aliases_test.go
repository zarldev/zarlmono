package openaicodex_test

import (
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openaicodex"
)

func TestRecoveredCodexAliases(t *testing.T) {
	for _, tc := range []struct {
		model         string
		input, output float64
	}{
		{"gpt-6.2-sol", 0.002, 0.010},
		{"gpt-6.2-astra", 0.010, 0.050},
		{"gpt-6.3-astra", 0.008, 0.040},
	} {
		t.Run(tc.model, func(t *testing.T) {
			if in, out, ok := openai.CostPer1k(tc.model); !ok || in != tc.input || out != tc.output {
				t.Fatalf("rate = %g/%g, known=%t", in, out, ok)
			}
			if openai.ContextWindowFor(tc.model) == 0 || !openai.SupportsResponsesReplay(tc.model) {
				t.Fatal("missing native model context or replay")
			}
			for _, effort := range []string{"low", "medium", "high", "xhigh"} {
				alias := tc.model + "-" + effort
				if openaicodex.BaseModelFor(alias) != tc.model || openaicodex.ContextWindowFor(alias) != openaicodex.ContextWindowFor(tc.model) || openaicodex.ContextWindowFor(alias) == 0 {
					t.Fatalf("invalid preset %s", alias)
				}
			}
		})
	}
}
