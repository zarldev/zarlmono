package openai_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
)

type interruptedUsageBody struct {
	reader    *strings.Reader
	interrupt func() error
	closed    bool
}

func (b *interruptedUsageBody) Read(p []byte) (int, error) {
	if b.reader.Len() != 0 {
		return b.reader.Read(p)
	}
	return 0, b.interrupt()
}
func (b *interruptedUsageBody) Close() error { b.closed = true; return nil }

func TestInterruptedStreamUsage(t *testing.T) {
	const nonzero = `{"prompt_tokens":20,"completion_tokens":4,"total_tokens":24,"prompt_tokens_details":{"cached_tokens":3,"cache_write_tokens":5},"completion_tokens_details":{"reasoning_tokens":2}}`
	report := func(usage string) string { return "data: {\"choices\":[],\"usage\":" + usage + "}\n\n" }
	finish := "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
	absent := "data: {\"choices\":[]}\n\n"
	want := llm.Usage{PromptTokens: 20, CompletionTokens: 4, TotalTokens: 24, CachedTokens: 3, CacheCreationTokens: 5, ReasoningTokens: 2, ReasoningTokensReported: true}

	tests := []struct {
		name          string
		data          string
		reported      bool
		want          llm.Usage
		decodeFailure bool
		complete      bool
		liteLLM       bool
		sidecars      bool
	}{
		{name: "nonzero", data: report(nonzero), reported: true, want: want},
		{name: "zero", data: report(`{}`), reported: true},
		{name: "absent", data: absent},
		{name: "null", data: report(`null`)},
		{name: "latest snapshot", data: report(`{"prompt_tokens":99}`) + report(nonzero), reported: true, want: want},
		{name: "zero replaces nonzero", data: report(nonzero) + report(`{}`), reported: true},
		{name: "null and absent keep snapshot", data: report(nonzero) + report(`null`) + absent, reported: true, want: want},
		{name: "decode failure keeps snapshot", data: report(nonzero) + "data: invalid-json\n\n", reported: true, want: want, decodeFailure: true},
		{name: "finish before interruption", data: finish + report(nonzero), reported: true, want: want},
		{name: "LiteLLM pricing and retained cost", data: report(`{"prompt_tokens":99,"cost":0.125}`) + report(nonzero), reported: true, want: want, liteLLM: true, sidecars: true},
		{name: "LiteLLM signed replay withheld", data: "data: {\"choices\":[{\"index\":0,\"delta\":{\"thinking_blocks\":[{\"type\":\"redacted_thinking\",\"data\":\"opaque\",\"index\":0}]},\"finish_reason\":\"stop\"}]}\n\n" + report(nonzero), reported: true, want: want, liteLLM: true},
		{name: "LiteLLM validation keeps snapshot", data: report(nonzero) + "data: {\"choices\":[{\"index\":0,\"delta\":{\"thinking_blocks\":[{\"type\":\"unknown\"}]}}]}\n\n", reported: true, want: want, liteLLM: true, decodeFailure: true},
		{name: "completed control", data: finish + report(nonzero) + "data: [DONE]\n\n", reported: true, want: want, complete: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, mode := range []string{"read error", "cancellation", "downstream stop"} {
				t.Run(mode, func(t *testing.T) {
					ctx, cancel := context.WithCancelCause(t.Context())
					defer cancel(nil)
					cause := errors.New("synthetic interruption")
					body := &interruptedUsageBody{reader: strings.NewReader(tt.data), interrupt: func() error {
						if tt.complete {
							return io.EOF
						}
						if mode == "cancellation" {
							cancel(cause)
							return context.Canceled
						}
						return cause
					}}
					client := &http.Client{Transport: optionTransport(func(request *http.Request) (*http.Response, error) {
						return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body, Request: request}, nil
					})}
					provider := openai.NewProvider("synthetic-key", openai.WithModel("gpt-4o"), openai.WithHTTPClient(client))
					if tt.liteLLM {
						provider = openai.NewProvider("synthetic-key", openai.WithModel("gpt-4o"), openai.WithHTTPClient(client), openai.WithLiteLLMChat())
					}
					var chunks []llm.CompletionChunk
					var terminal error
					errorsSeen := 0
					provider.Complete(ctx, llm.CompletionRequest{Stream: true, Messages: []llm.Message{{Role: llm.RoleUser, Content: "go"}}})(func(chunk llm.CompletionChunk, err error) bool {
						if terminal != nil {
							t.Fatal("yield after terminal error")
						}
						if err != nil {
							if !reflect.DeepEqual(chunk, llm.CompletionChunk{}) {
								t.Fatalf("terminal chunk = %+v, want zero", chunk)
							}
							terminal = err
							errorsSeen++
							return true
						}
						chunks = append(chunks, chunk.Clone())
						return mode != "downstream stop"
					})
					if !body.closed {
						t.Fatal("response body not closed")
					}
					wantChunks := 0
					if tt.reported {
						wantChunks = 1
					}
					if len(chunks) != wantChunks {
						t.Fatalf("metadata chunks=%+v, want %d; terminal=%v", chunks, wantChunks, terminal)
					}
					if tt.reported {
						got := chunks[0]
						if !got.UsageReported || got.Usage != tt.want {
							t.Fatalf("usage=%+v reported=%v, want %+v", got.Usage, got.UsageReported, tt.want)
						}
						if tt.sidecars {
							if got.PricingUsage == nil || got.Execution == nil {
								t.Fatalf("missing pricing sidecars: %+v", got)
							}
							if got.PricingUsage.Input.Total != (llm.TokenQuantity{Tokens: 20, Known: true}) || got.PricingUsage.Input.CacheWrite != (llm.TokenQuantity{Tokens: 5, Known: true}) || got.Execution.PromptCacheReadTokens != (llm.TokenQuantity{Tokens: 3, Known: true}) || !got.Execution.ReportedCost.Reported || got.Execution.ReportedCost.Amount != 0.125 {
								t.Fatalf("pricing=%+v execution=%+v", got.PricingUsage, got.Execution)
							}
						}
						if got.Content != "" || got.Thinking != "" || len(got.ToolCalls) != 0 || len(got.CompletedItems) != 0 || (!tt.complete && got.FinishReason != llm.FinishReasons.UNKNOWN) {
							t.Fatalf("unexpected recovery metadata: %+v", got)
						}
						if tt.complete && got.FinishReason != llm.FinishReasons.STOP {
							t.Fatalf("completed finish=%v", got.FinishReason)
						}
					}
					if tt.complete || (mode == "downstream stop" && tt.reported) {
						if terminal != nil {
							t.Fatalf("unexpected terminal error: %v", terminal)
						}
					} else {
						if errorsSeen != 1 {
							t.Fatalf("terminal errors=%d, want 1", errorsSeen)
						}
						if !tt.decodeFailure && !errors.Is(terminal, cause) {
							t.Fatalf("terminal=%v, want cause %v", terminal, cause)
						}
					}
				})
			}
		})
	}
}

func TestInterruptedStreamUsageStopsWithConsumer(t *testing.T) {
	body := &interruptedUsageBody{reader: strings.NewReader("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7}}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"one\"}}]}\n\n"), interrupt: func() error {
		t.Fatal("stream read after downstream stop")
		return io.ErrUnexpectedEOF
	}}
	client := &http.Client{Transport: optionTransport(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body, Request: request}, nil
	})}
	provider := openai.NewProvider("synthetic-key", openai.WithHTTPClient(client))
	yields := 0
	provider.Complete(t.Context(), llm.CompletionRequest{Stream: true, Messages: []llm.Message{{Role: llm.RoleUser, Content: "go"}}})(func(chunk llm.CompletionChunk, err error) bool {
		yields++
		if err != nil || chunk.Content != "one" || chunk.UsageReported {
			t.Fatalf("chunk=%+v err=%v", chunk, err)
		}
		return false
	})
	if yields != 1 || !body.closed {
		t.Fatalf("yields=%d closed=%v", yields, body.closed)
	}
}
