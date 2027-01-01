package session_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
)

func TestStartupDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		want  string
	}{
		{"locked", prefs.ErrCredentialsLocked, "credential vault locked"},
		{"disabled", backends.ErrProviderDisabled, "provider disabled"},
		{"missing", backends.ErrProviderNotFound, "unknown provider"},
		{"timeout", context.DeadlineExceeded, "provider setup timed out"},
		{"unclassified", errors.New("private error body"), "provider setup failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := session.Launch{Root: t.TempDir(), Prepare: func(context.Context, string) (*engine.Settings, engine.TargetUpdate, error) {
				return nil, engine.TargetUpdate{}, fmt.Errorf("private provider URL: %w", tc.cause)
			}}
			var thread session.Thread
			t.Cleanup(thread.Close)
			thread.Send(t.Context(), cfg, "hello")
			settle(t, &thread)
			who, text := thread.Message(thread.Len() - 1)
			if who != "session" || text != thread.Status() || !strings.HasPrefix(text, tc.want) || strings.Contains(text, "private") {
				t.Fatalf("unsafe or missing diagnosis: %q %q", who, text)
			}
		})
	}
}

func TestMissingWorkspaceRetry(t *testing.T) {
	calls := 0
	cfg := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		calls++
		return func(yield func(llm.CompletionChunk, error) bool) { yield(llm.CompletionChunk{Content: "ready"}, nil) }
	})
	var thread session.Thread
	t.Cleanup(thread.Close)
	missing := cfg
	missing.Root = filepath.Join(cfg.Root, "not-created")
	thread.Send(t.Context(), missing, "hello")
	settle(t, &thread)
	if !strings.HasPrefix(thread.Status(), "workspace not found") || strings.Contains(thread.Status(), missing.Root) || calls != 0 || thread.FailedPrompt() != "hello" {
		t.Fatalf("bad startup state: %q, calls %d", thread.Status(), calls)
	}
	thread.Send(t.Context(), cfg, thread.FailedPrompt())
	settle(t, &thread)
	if calls != 1 || thread.Status() != "ready" || thread.FailedPrompt() != "" {
		t.Fatalf("retry: %s, calls %d", thread.Status(), calls)
	}
}

func TestTurnQuotaHintDoesNotEchoProviderResponse(t *testing.T) {
	cfg := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			yield(llm.CompletionChunk{}, &llm.RateLimitError{Permanent: true, Message: "private upstream details"})
		}
	})
	var thread session.Thread
	t.Cleanup(thread.Close)
	if !thread.Send(t.Context(), cfg, "hello") {
		t.Fatal("turn not admitted")
	}
	settle(t, &thread)
	if got := thread.Status(); !strings.Contains(got, "quota exhausted") || strings.Contains(got, "private") {
		t.Fatalf("unsafe or unclassified rate limit: %q", got)
	}
	if thread.FailedPrompt() != "hello" {
		t.Fatal("retry lost the prompt")
	}
}
