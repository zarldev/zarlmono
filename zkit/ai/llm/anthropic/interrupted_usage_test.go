package anthropic_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/anthropic"
)

type interruptedUsageTransport func(*http.Request) (*http.Response, error)

func (f interruptedUsageTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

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
	const nonzero = `{"input_tokens":10,"output_tokens":1,"cache_creation_input_tokens":8,"cache_read_input_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":3,"ephemeral_1h_input_tokens":5}}`
	report := func(usage string) string {
		return "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-test\",\"content\":[],\"usage\":" + usage + "}}\n\n"
	}
	delta := func(usage string) string {
		return "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":" + usage + "}\n\n"
	}
	absent := "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{}}\n\n"
	want := llm.Usage{PromptTokens: 20, CompletionTokens: 1, TotalTokens: 21, CachedTokens: 2, CacheCreationTokens: 8, CacheCreation5mTokens: 3, CacheCreation1hTokens: 5}
	updated := want
	updated.CompletionTokens = 4
	updated.TotalTokens = 24
	zeroOutput := want
	zeroOutput.CompletionTokens = 0
	zeroOutput.TotalTokens = 20

	tests := []struct {
		name          string
		data          string
		reported      bool
		want          llm.Usage
		decodeFailure bool
		complete      bool
	}{
		{name: "nonzero", data: report(nonzero), reported: true, want: want},
		{name: "zero", data: report(`{}`), reported: true},
		{name: "absent", data: absent},
		{name: "null", data: report(`null`) + delta(`null`)},
		{name: "latest cumulative", data: report(nonzero) + delta(`{"output_tokens":2}`) + delta(`{"output_tokens":4}`), reported: true, want: updated},
		{name: "explicit zero output", data: report(nonzero) + delta(`{"output_tokens":0}`), reported: true, want: zeroOutput},
		{name: "null and absent keep snapshot", data: report(nonzero) + delta(`null`) + absent + delta(`{"input_tokens":10}`), reported: true, want: want},
		{name: "invalid aggregate keeps snapshot", data: report(nonzero) + delta(`{"output_tokens":-1}`), reported: true, want: want},
		{name: "invalid aggregate alone", data: report(`{"input_tokens":-1}`)},
		{name: "decode failure keeps snapshot", data: report(nonzero) + "event: message_delta\ndata: invalid-json\n\n", reported: true, want: want, decodeFailure: true},
		{name: "accumulation failure keeps snapshot", data: report(nonzero) + "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":7,\"delta\":{\"type\":\"text_delta\",\"text\":\"bad index\"}}\n\n", reported: true, want: want, decodeFailure: true},
		{name: "finish before interruption", data: report(nonzero) + delta(`{"output_tokens":4}`), reported: true, want: updated},
		{name: "completed control", data: report(nonzero) + delta(`{"output_tokens":4}`) + "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n", reported: true, want: updated, complete: true},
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
					client := &http.Client{Transport: interruptedUsageTransport(func(request *http.Request) (*http.Response, error) {
						return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body, Request: request}, nil
					})}
					provider := anthropic.NewProvider("synthetic-key", anthropic.WithHTTPClient(client))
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
	body := &interruptedUsageBody{reader: strings.NewReader("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"role\":\"assistant\",\"content\":[],\"usage\":{\"input_tokens\":7}}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"one\"}}\n\n"), interrupt: func() error {
		t.Fatal("stream read after downstream stop")
		return io.ErrUnexpectedEOF
	}}
	client := &http.Client{Transport: interruptedUsageTransport(func(request *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body, Request: request}, nil
	})}
	provider := anthropic.NewProvider("synthetic-key", anthropic.WithHTTPClient(client))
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
