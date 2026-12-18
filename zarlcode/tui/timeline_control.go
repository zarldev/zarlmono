package tui

import (
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
)

func (tl *timeline) addControl(turnID string, control runner.ReplayControl) {
	// Retain audit records without projecting them into the chat timeline.
	tl.applyTranscript(transcript.ControlRecorded{TurnID: turnID, Control: control})
}
