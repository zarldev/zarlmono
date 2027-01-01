package ui_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestSlashSuggestionsTrackDraftAndChooseByKeyboard(t *testing.T) {
	s := openScreen(t, session.Launch{Root: t.TempDir()})
	u := s.v.UI
	s.click("draft")
	u.TextInput("/")
	s.frames(1)
	if root := slashSuggestionsRoot(t, u); root.Modal || root.SetSize < 3 || u.Focused() != "draft" {
		t.Fatalf("slash suggestions should open inline with the composer focused: %+v, focus %q", root, u.Focused())
	}
	u.TextInput("ch")
	s.frames(1)
	rows := slashSuggestionRows(t, u)
	if len(rows) != 2 || !strings.HasPrefix(rows[0].Name, "/changes ") || !strings.HasPrefix(rows[1].Name, "/checks ") || rows[0].Selected != f.AccessibilityTrue {
		t.Fatalf("filtered /ch results: %+v", rows)
	}
	for _, step := range []struct {
		key      f.Key
		selected int
	}{{f.KeyDown, 1}, {f.KeyUp, 0}} {
		pressCommandKey(t, s, step.key, f.Modifiers{})
		rows = slashSuggestionRows(t, u)
		if u.Focused() != "draft" || rows[step.selected].Selected != f.AccessibilityTrue || s.text("draft") != "/ch" {
			t.Fatalf("arrow %s should only move selection: %+v, focus %q", step.key, rows, u.Focused())
		}
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	if heading := s.text("inspect-heading"); heading != "changes" || s.text("draft") != "" || u.Visible("slash-suggestions") || u.Focused() != "draft" {
		t.Fatalf("Enter did not execute /changes and return to the composer: heading %q, draft %q, focus %q", heading, s.text("draft"), u.Focused())
	}
}

func TestSlashSuggestionsChooseByPointer(t *testing.T) {
	s := openScreen(t, session.Launch{Root: t.TempDir()})
	u := s.v.UI
	s.click("draft")
	u.TextInput("/ag")
	s.frames(1)
	rows := slashSuggestionRows(t, u)
	if len(rows) != 2 || !strings.HasPrefix(rows[0].Name, "/agents ") || !strings.HasPrefix(rows[1].Name, "/agent ") || rows[0].Actions&f.AccessibilityActivate == 0 {
		t.Fatalf("/ag should offer an accessible /agents action: %+v", rows)
	}
	row := rows[0].Bounds
	x, y := row.X+8, row.Y+row.H/2
	u.PointerDown(x, y)
	u.PointerUp(x, y)
	s.frames(2)
	if !strings.HasPrefix(s.text("inspect-heading"), "Agent runs") || s.text("draft") != "" || u.Focused() != "draft" {
		t.Fatalf("click did not execute /agents and return to the composer; focus=%q: %s", u.Focused(), s.accessible())
	}
}

func TestSlashSuggestionsLeaveOrdinaryDraftsAlone(t *testing.T) {
	for _, tc := range []struct{ name, draft string }{
		{"path", "/changes/README.md"},
		{"prose", "/changes to investigate"},
		{"not at start", "inspect /changes"},
		{"indented", " /changes"},
		{"unknown", "/unmatched"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openScreen(t, session.Launch{Root: t.TempDir()})
			u := s.v.UI
			s.click("draft")
			u.TextInput(tc.draft)
			s.frames(1)
			if u.Visible("slash-suggestions") {
				t.Fatalf("suggestions shown for ordinary draft %q", tc.draft)
			}
			pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Shift: true})
			if got := s.text("draft"); got != tc.draft+"\n" {
				t.Fatalf("Shift+Enter changed ordinary draft to %q", got)
			}
		})
	}
}

func TestSlashSuggestionsEscapeDoesNotStopTurn(t *testing.T) {
	provider := heldSuggestionTurn{release: make(chan struct{})}
	launch := sessionLaunch(t, provider)
	launch.Store = nil
	s := openScreen(t, launch)
	u := s.v.UI
	s.click("draft")
	u.TextInput("start a turn")
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Control: true})
	if !u.Visible("stop") {
		t.Fatal("fixture did not start a turn")
	}
	u.TextInput("/a")
	s.frames(1)
	slashSuggestionsRoot(t, u)
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	if u.Visible("slash-suggestions") || s.text("draft") != "/a" || u.Focused() != "draft" {
		t.Fatalf("Escape should only dismiss suggestions; draft %q, focus %q", s.text("draft"), u.Focused())
	}
	u.TextInput("g")
	s.frames(1)
	slashSuggestionsRoot(t, u)
	close(provider.release)
	deadline := time.Now().Add(5 * time.Second)
	for u.Visible("stop") && time.Now().Before(deadline) {
		s.frames(1)
	}
	if u.Visible("stop") || !strings.Contains(s.accessible(), "turn finished after Escape") {
		t.Fatalf("running turn did not finish after suggestion dismissal: %s", s.accessible())
	}
}

type heldSuggestionTurn struct{ release chan struct{} }

func (heldSuggestionTurn) Name() string { return "fixture" }

func (p heldSuggestionTurn) Complete(ctx context.Context, _ llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		select {
		case <-ctx.Done():
			return
		case <-p.release:
			if ctx.Err() == nil {
				yield(llm.CompletionChunk{Content: "turn finished after Escape"}, nil)
			}
		}
	}
}

func slashSuggestionsRoot(t *testing.T, u *f.UI) f.AccessibilityNode {
	t.Helper()
	tree := u.AccessibilityTree()
	index := slices.IndexFunc(tree, func(node f.AccessibilityNode) bool {
		return node.Role == f.AccessibilityList && node.Name == "Slash command suggestions"
	})
	if index < 0 {
		t.Fatal("slash suggestions missing from the accessibility tree")
	}
	return tree[index]
}

func slashSuggestionRows(t *testing.T, u *f.UI) []f.AccessibilityNode {
	t.Helper()
	root := slashSuggestionsRoot(t, u)
	var rows []f.AccessibilityNode
	for _, node := range u.AccessibilityTree() {
		if node.Parent == root.ID && node.Role == f.AccessibilityListItem {
			rows = append(rows, node)
		}
	}
	return rows
}
