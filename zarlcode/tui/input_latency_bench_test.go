package tui_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zarlcode/tui/teasink"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func warmInputHistory(ui *tui.UI, count int, graphics bool) {
	if graphics {
		ui.CaptureTerminalGraphicsOutput(os.Stdout) // exercise publication, no terminal I/O
	}
	ui.Update(tea.WindowSizeMsg{Width: 120, Height: 48})
	messages := make([]llm.Message, count)
	for i := range messages {
		messages[i] = llm.Message{Role: llm.RoleUser, Content: "Synthetic history"}
	}
	ui.AddTranscriptMessages(messages)
}

// BenchmarkInputFrame includes Update and the renderer's View call, but not a
// terminal write. Alternate insert/backspace to keep the prompt length bounded.
func BenchmarkInputFrame(b *testing.B) {
	for _, history := range []int{100, 10000} {
		for _, graphics := range []bool{false, true} {
			for _, running := range []bool{false, true} {
				b.Run(fmt.Sprintf("history=%d/graphics=%t/running=%t", history, graphics, running), func(b *testing.B) {
					ui := tui.New()
					warmInputHistory(ui, history, graphics)
					if running {
						ui.Update(teasink.ConversationStartedMsg{TaskID: "bench", Prompt: "working"})
					}
					_ = ui.View()
					keys := [...]tea.KeyPressMsg{{Code: 'x', Text: "x"}, {Code: tea.KeyBackspace}}
					i := 0
					b.ReportAllocs()
					for b.Loop() {
						ui.Update(keys[i])
						_ = ui.View()
						i ^= 1
					}
				})
			}
		}
	}
}

func TestBeforeFirstAndSecondEnterFrame(t *testing.T) {
	f := newBeforeFixture(t)
	f.ui.SetStartupReady(true)
	f.ui.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	for _, prompt := range []string{"first prompt", "second prompt"} {
		var called time.Time
		f.provider.check = func(context.Context) { called = time.Now() }
		f.ui.Update(tea.KeyPressMsg{Code: 'p', Text: prompt})
		_ = f.ui.View()
		start := time.Now()
		_, cmd := f.ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		view := f.ui.View()
		frame := time.Since(start)
		if !singleUserRow(view.Content, prompt) || f.ui.ComposerText() != "" {
			t.Errorf("%s missing from Enter frame or duplicated", prompt)
		}
		driveBeforeCommand(f, cmd)
		f.sink.Drain()
		f.mu.Lock()
		events := f.events
		f.events = nil
		f.mu.Unlock()
		if called.IsZero() || len(events) == 0 {
			t.Fatalf("no dispatch: %s", f.ui.ToastText())
		}
		for i, event := range events {
			_, next := f.ui.Update(event)
			if i == len(events)-1 {
				driveBeforeCommand(f, next)
			}
		}
		p := f.ui.PerformanceDiagnostics()
		t.Logf("%s: frame=%v capture=%v queue=%v save=%v dispatch=%v", prompt, frame, p.BeforeCaptureDuration, p.BeforeQueueDuration, p.BeforeSaveDuration, called.Sub(start))
		if !singleUserRow(f.ui.View().Content, prompt) {
			t.Errorf("%s missing or duplicated after settlement: %s", prompt, ansi.Strip(f.ui.View().Content))
		}
	}
}

func singleUserRow(content, prompt string) bool {
	plain := ansi.Strip(content)
	// The session title and composer can also contain the prompt. Only
	// count message bodies immediately beneath their role heading.
	matches := 0
	heading := false
	for line := range strings.SplitSeq(plain, "\n") {
		line = strings.TrimSpace(line)
		if heading && strings.HasPrefix(line, prompt) {
			matches++
		}
		heading = strings.HasPrefix(line, "you")
	}
	return matches == 1
}

// BenchmarkEnterFrame measures durable dispatch against an immediate provider.
// Run with -benchtime=1x -count=5. Replay buffered events in order, painting
// each one; this measures local work, not network latency or terminal refresh.
func BenchmarkEnterFrame(b *testing.B) {
	for _, history := range []int{100, 10000} {
		b.Run(fmt.Sprintf("history=%d", history), func(b *testing.B) {
			var frame, prompt, dispatch, output time.Duration
			for b.Loop() {
				b.StopTimer()
				f := newBeforeFixture(b)
				f.ui.SetStartupReady(true)
				f.provider.check = func(context.Context) {}
				settleRewindTurn(b, f, "warmup")
				warmInputHistory(f.ui, history, true)
				driveBeforeCommand(f, f.ui.DrainTranscriptPersistence())
				if f.ui.PersistedTranscriptRevision() < uint64(history) {
					b.Fatalf("history not persisted: %d %s", f.ui.PersistedTranscriptRevision(), f.ui.ToastText())
				}
				const text = "measure this prompt"
				f.ui.Update(tea.KeyPressMsg{Code: 'm', Text: text})
				_ = f.ui.View()
				var called time.Time
				f.provider.check = func(context.Context) { called = time.Now() }
				b.StartTimer()
				start := time.Now()
				_, cmd := f.ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				view := f.ui.View()
				frame += time.Since(start)
				visible := singleUserRow(view.Content, text)
				if visible {
					prompt += time.Since(start)
				}
				driveBeforeCommand(f, cmd)
				f.sink.Drain()
				if called.IsZero() {
					b.Fatalf("no dispatch: %s", f.ui.ToastText())
				}
				dispatch += called.Sub(start)
				f.mu.Lock()
				events := f.events
				f.events = nil
				f.mu.Unlock()
				answered := false
				for _, event := range events {
					f.ui.Update(event)
					content := ansi.Strip(f.ui.View().Content)
					_, after, found := strings.Cut(content, text)
					if !visible && singleUserRow(content, text) {
						visible = true
						prompt += time.Since(start)
					}
					if found && strings.Contains(after, "answer") {
						answered = true
						output += time.Since(start)
						break
					}
				}
				if !answered {
					b.Fatal("response not visible")
				}
			}
			for name, total := range map[string]time.Duration{"frame": frame, "prompt": prompt, "dispatch": dispatch, "output": output} {
				b.ReportMetric(float64(total.Microseconds())/float64(b.N), "us/"+name)
			}
		})
	}
}
