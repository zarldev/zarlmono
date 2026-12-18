package tui

import (
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

func effectSummaries(effects []tools.Effect) []string { return transcript.EffectSummaries(effects) }
