package tui

import "github.com/zarldev/zarlmono/zarlcode/transcript"

func redactToolInputText(text string) string { return transcript.RedactToolInputText(text) }

func escapeToolInputControls(text string) string { return transcript.EscapeToolInputControls(text) }

func redactToolInputValue(value any) any { return transcript.RedactToolInputValue(value) }

func presentToolCall(name string, parameters map[string]any, raw string) (string, string) {
	return transcript.ToolCallInput(name, parameters, raw)
}
