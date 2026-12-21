package cli_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/cli"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type quickAskProvider struct {
	request    llm.CompletionRequest
	fail       bool
	afterFirst func()
}

func (*quickAskProvider) Name() string { return "fixture" }

func (p *quickAskProvider) Complete(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
	p.request = req
	return func(yield func(llm.CompletionChunk, error) bool) {
		if !yield(llm.CompletionChunk{Content: "Hé"}, nil) {
			return
		}
		if p.afterFirst != nil {
			p.afterFirst()
		}
		if p.fail {
			yield(llm.CompletionChunk{}, errors.New("broken stream"))
			return
		}
		yield(llm.CompletionChunk{Content: "llo"}, nil)
	}
}

func TestQuickAskCapabilities(t *testing.T) {
	var out, diagnostic bytes.Buffer
	cmd := cli.QuickAskCommand{Build: func(context.Context) (llm.Provider, error) {
		t.Fatal("capability probe built a provider")
		return nil, errors.New("unexpected provider build")
	}}
	if code := cmd.Execute(t.Context(), []string{"--capabilities"}, strings.NewReader(""), &out, &diagnostic); code != 0 || out.String() != "quick-zarl-v3\n" || diagnostic.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), diagnostic.String())
	}
	out.Reset()
	if code := cli.RunQuickAsk([]string{"--capabilities"}, strings.NewReader(""), &out, &diagnostic); code != 0 || out.String() != "quick-zarl-v3\n" || diagnostic.Len() != 0 {
		t.Fatalf("entrypoint: code=%d stdout=%q stderr=%q", code, out.String(), diagnostic.String())
	}
}

func TestQuickAskConversation(t *testing.T) {
	var out, diagnostic bytes.Buffer
	provider := &quickAskProvider{afterFirst: func() {
		if out.String() != "\"Hé\"\n" {
			t.Fatalf("before second chunk: %q", out.String())
		}
	}}
	cmd := cli.QuickAskCommand{Build: func(context.Context) (llm.Provider, error) { return provider, nil }}
	input := `{"messages":[{"role":"user","content":"first"},{"role":"assistant","content":"reply"},{"role":"user","content":"last"}]}`
	if code := cmd.Execute(t.Context(), nil, strings.NewReader(input+"\n  "), &out, &diagnostic); code != 0 || out.String() != "\"Hé\"\n\"llo\"\n" || diagnostic.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), diagnostic.String())
	}
	if !provider.request.Stream || len(provider.request.Tools) != 3 || len(provider.request.Messages) != 4 || provider.request.Messages[0].Role != llm.RoleSystem || provider.request.Messages[1].Content != "first" || provider.request.Messages[2].Role != llm.RoleAssistant || provider.request.Messages[3].Content != "last" {
		t.Fatalf("unexpected request: %+v", provider.request)
	}
}

func TestQuickAskRejectsInvalidInputBeforeProvider(t *testing.T) {
	cmd := cli.QuickAskCommand{Build: func(context.Context) (llm.Provider, error) {
		t.Fatal("invalid input built a provider")
		return nil, errors.New("unexpected provider build")
	}}
	for _, input := range []string{"", "null", `{}`, `{"messages":[]}`, `{"messages":[{"role":"system","content":"x"}]}`, `{"messages":[{"role":"user"}]}`, `{"messages":[{"role":"user","content":123}]}`, `{"messages":[{"role":"user","content":"x","tool_calls":[]}]}`, `{"messages":[{"role":"user","content":"x"}]} {}`} {
		t.Run(input, func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			if code := cmd.Execute(t.Context(), nil, strings.NewReader(input), &out, &diagnostic); code != 2 || out.Len() != 0 || diagnostic.Len() == 0 {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), diagnostic.String())
			}
		})
	}
}

func TestQuickAskFailurePreservesOnlyEmittedText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(context.Context) (llm.Provider, error)
		want  string
	}{
		{"build", func(context.Context) (llm.Provider, error) { return nil, errors.New("no provider") }, ""},
		{"stream", func(context.Context) (llm.Provider, error) { return &quickAskProvider{fail: true}, nil }, "\"Hé\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			cmd := cli.QuickAskCommand{Build: tc.build}
			if code := cmd.Execute(t.Context(), nil, strings.NewReader(`{"messages":[{"role":"user","content":"hi"}]}`), &out, &diagnostic); code != 1 || out.String() != tc.want || diagnostic.Len() == 0 {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out.String(), diagnostic.String())
			}
		})
	}
}
