package anthropic

import "github.com/anthropics/anthropic-sdk-go"

// streamUsageSnapshot tracks explicit cumulative reports independently of the
// message accumulator: absent/null output usage must not overwrite a prior
// count with the SDK's zero value. Only validated snapshots are retained by the
// caller, including cache details from message_start.
func streamUsageSnapshot(previous anthropic.Usage, event anthropic.MessageStreamEventUnion) (anthropic.Usage, bool) {
	switch event.Type {
	case "message_start":
		return event.Message.Usage, event.Message.JSON.Usage.Valid()
	case "message_delta":
		if !event.JSON.Usage.Valid() {
			return previous, false
		}
		usage := event.Usage
		if usage.JSON.InputTokens.Valid() {
			previous.InputTokens = usage.InputTokens
		}
		if usage.JSON.OutputTokens.Valid() {
			previous.OutputTokens = usage.OutputTokens
		}
		if usage.JSON.CacheCreationInputTokens.Valid() {
			previous.CacheCreationInputTokens = usage.CacheCreationInputTokens
		}
		if usage.JSON.CacheReadInputTokens.Valid() {
			previous.CacheReadInputTokens = usage.CacheReadInputTokens
		}
		return previous, true
	default:
		return previous, false
	}
}
