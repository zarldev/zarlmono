package rewind_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openaicodex"
)

func TestCodexEmptyToolResultReplay(t *testing.T) {
	t.Parallel()
	messages := []llm.Message{
		{Role: llm.RoleUser, Content: "inspect"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{toolCall("read1")}},
		{Role: llm.RoleTool, ToolCallID: "read1"},
	}
	before := codexRequestInput(t, messages)
	var items []struct {
		Type   string `json:"type"`
		CallID string `json:"call_id"`
		Output string `json:"output"`
	}
	if err := json.Unmarshal(before, &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[2].Type != "function_call_output" || items[2].CallID != "read1" || items[2].Output != "(no output)" {
		t.Fatal("Codex did not project the empty result for the original call")
	}
	target := rewind.Target{Provider: "openai-codex", Model: "gpt-5.6"}
	encoded, err := rewind.EncodeResume(1, messages, target, "turn", 1, rewind.InitialContinuation{})
	if err != nil {
		t.Fatal(err)
	}
	head, err := rewind.DecodeResume(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(head.Context, messages) || head.Context[2].Content != "" {
		t.Fatal("the wire placeholder must not replace the stored empty result")
	}
	if !bytes.Equal(before, codexRequestInput(t, head.Context)) {
		t.Fatal("Codex input changed across save/resume")
	}
}

func codexRequestInput(t *testing.T, messages []llm.Message) json.RawMessage {
	t.Helper()
	inputs := make(chan json.RawMessage, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Input json.RawMessage `json:"input"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		select {
		case inputs <- body.Input:
		default:
			t.Error("unexpected additional request")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
	}))
	defer server.Close()
	p := openaicodex.NewProvider(
		openaicodex.StaticTokenSource{T: openaicodex.Token{Access: "fixture", AccountID: "fixture", Expires: time.Now().Add(time.Hour)}},
		openaicodex.WithBaseURL(server.URL), openaicodex.WithNoRetry())
	for _, err := range p.Complete(t.Context(), llm.CompletionRequest{Messages: messages, Stream: true}) {
		if err != nil {
			t.Fatal(err)
		}
	}
	select {
	case input := <-inputs:
		return input
	default:
		t.Fatal("missing Codex request")
		return nil
	}
}

func TestCodexEmptyToolResultBoundaries(t *testing.T) {
	t.Parallel()
	call := llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{toolCall("a")}}
	empty := llm.Message{Role: llm.RoleTool, ToolCallID: "a"}
	for _, tc := range []struct {
		name     string
		messages []llm.Message
	}{
		{"orphan", []llm.Message{empty}},
		{"missing result", []llm.Message{call}},
		{"wrong ID", []llm.Message{call, {Role: llm.RoleTool, ToolCallID: "b"}}},
		{"duplicate", []llm.Message{call, empty, empty}},
		{"parts without text body", []llm.Message{call, {Role: llm.RoleTool, ToolCallID: "a", Parts: []llm.ContentPart{llm.TextPart("attachment")}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := rewind.ValidateContext(tc.messages, "openai-codex"); !errors.Is(err, rewind.ErrInvalid) {
				t.Fatalf("expected invalid checkpoint, got %v", err)
			}
		})
	}
}
