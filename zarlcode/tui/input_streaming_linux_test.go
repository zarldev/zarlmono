//go:build linux

package tui_test

import (
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
)

func TestLongHistoryStreamingInputPTY(t *testing.T) {
	// Isolate terminal I/O from the cost of importing 10k synthetic rows on
	// shutdown. BenchmarkEnterFrame covers persisted history separately.
	f := &beforeFixture{ui: tui.New(), sink: teasink.New(nil)}
	t.Cleanup(f.sink.Close)
	warmInputHistory(f.ui, 10000, false)
	f.ui.Update(teasink.ConversationStartedMsg{TaskID: "typing", Prompt: "synthetic stream"})
	terminal := startRewindTerminal(t, f)
	terminal.waitText(t, "▏")
	const typed = "一二三四五六七八"
	for _, glyph := range typed {
		terminal.program.Send(teasink.ContentMsg{TaskID: "typing", Delta: strings.Repeat("response ", 40)})
		marker := string(glyph)
		terminal.keys(t, marker)
		terminal.waitText(t, marker)
	}
	paste := strings.Repeat("synthetic paste ", 512) + "END"
	started := time.Now()
	terminal.keys(t, "\x1b[200~"+paste+"\x1b[201~")
	terminal.waitComposer(t, typed+paste)
	t.Logf("PTY 8 KiB bracketed paste to editor: %s (10ms observation polling)", time.Since(started))
	terminal.stop(t)
}
