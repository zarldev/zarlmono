package engine_test

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/zarldev/zarlmono/zkit/agent/inference"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/anthropic"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
)

type interruptedUsageTransport struct {
	events string
	err    error
}

func (tr interruptedUsageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	body := io.MultiReader(strings.NewReader(tr.events), iotest.ErrReader(tr.err))
	return &http.Response{StatusCode: http.StatusOK, Request: req, Body: io.NopCloser(body),
		Header: http.Header{"Content-Type": {"text/event-stream"}}}, nil
}

func TestInterruptedProviderUsageSettlesOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		events string
		build  func(*http.Client) llm.Provider
	}{
		{"openai", `data: {"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}` + "\n\n", func(client *http.Client) llm.Provider {
			return openai.NewProvider("fixture", openai.WithModel("gpt-4o"), openai.WithHTTPClient(client))
		}},
		{"anthropic", "event: message_start\n" + `data: {"type":"message_start","message":{"id":"msg_1","role":"assistant","type":"message","model":"test","content":[],"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n", func(client *http.Client) llm.Provider {
			return anthropic.NewProvider("fixture", anthropic.WithHTTPClient(client))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cause := errors.New("fixture stream interrupted")
			provider := tc.build(&http.Client{Transport: interruptedUsageTransport{events: tc.events, err: cause}})
			account := inference.New()
			run := runner.New(runner.ClientFromProvider(provider), runner.WithInferenceScope(inference.Scope{Account: account}))
			result := run.Run(t.Context(), runner.TaskSpec{ID: "root", Prompt: "test"})
			if !errors.Is(result.Err, cause) || result.TotalUsage == nil || result.TotalUsage.TotalTokens != 10 {
				t.Fatalf("interrupted attempt: usage=%+v err=%v", result.TotalUsage, result.Err)
			}
			got := account.Snapshot()
			if got.Active != 0 || got.Admitted != 1 || got.Settled != 1 || got.Unknown != 0 || got.Tokens != 10 {
				t.Fatalf("account after interruption: %+v", got)
			}
		})
	}
}
