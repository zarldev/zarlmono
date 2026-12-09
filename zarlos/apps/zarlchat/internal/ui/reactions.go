package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

func reactionSummary(reactions []chat.Reaction) string {
	counts := make(map[string]int)
	for _, reaction := range reactions {
		if reaction.Text != "" {
			counts[reaction.Text]++
		}
	}
	keys := make([]string, 0, len(counts))
	for text := range counts {
		keys = append(keys, text)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, text := range keys {
		parts = append(parts, fmt.Sprintf("%s %d", text, counts[text]))
	}
	return strings.Join(parts, "  ")
}
