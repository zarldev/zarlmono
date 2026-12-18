package tui

import (
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/transcript"
)

func toolArgHint(name string, params map[string]any) string {
	return transcript.ToolArgHint(name, params)
}

// firstLine returns the first non-empty line of s, trimmed.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}
