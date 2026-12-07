package rewind

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// EncodeLegacyContext keeps an ordinary session's message array distinct from
// an exact resume head. Only messages that JSON would change use a replay envelope.
func EncodeLegacyContext(messages []llm.Message) ([]byte, error) {
	if validStrings(reflect.ValueOf(messages)) {
		return json.Marshal(messages)
	}
	entries := make([]json.RawMessage, len(messages))
	for i, msg := range messages {
		var err error
		if validStrings(reflect.ValueOf(msg)) {
			entries[i], err = json.Marshal(msg)
		} else {
			entries[i], err = runner.MarshalReplayMessage(runner.ReplayMessage{Message: msg})
		}
		if err != nil {
			return nil, fmt.Errorf("encode message %d: %w", i+1, ErrInvalid)
		}
	}
	return json.Marshal(entries)
}

// DecodeLegacyContext restores plain and byte-preserving messages, then checks
// the entire sequence (including tool ordering) against the saved provider.
func DecodeLegacyContext(data []byte, provider string) ([]llm.Message, error) {
	var entries []json.RawMessage
	if !validJSONText(data) || json.Unmarshal(data, &entries) != nil {
		return nil, ErrInvalid
	}
	messages := make([]llm.Message, len(entries))
	for i, entry := range entries {
		var stored struct {
			llm.Message
			Encoding json.RawMessage `json:"encoding"`
		}
		if err := json.Unmarshal(entry, &stored); err != nil {
			return nil, ErrInvalid
		}
		if stored.Encoding == nil {
			messages[i] = stored.Message
			continue
		}
		record, err := runner.UnmarshalReplayMessage(entry)
		if err != nil || !record.AdmittedToModelContext() {
			return nil, fmt.Errorf("decode message %d: %w", i+1, ErrInvalid)
		}
		messages[i] = record.Message
	}
	if err := ValidateLegacyContext(messages, provider); err != nil {
		return nil, err
	}
	return messages, nil
}
