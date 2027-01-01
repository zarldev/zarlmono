package ui_test

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

type sessionModel struct{ inputs chan []llm.Message }

func (m sessionModel) Name() string { return "fixture" }
func (m sessionModel) Complete(_ context.Context, r llm.CompletionRequest) llm.CompletionStream {
	m.inputs <- r.Messages
	return func(yield func(llm.CompletionChunk, error) bool) {
		for _, s := range []string{"## Summary\n\nA **bold** word and `variable`.\n\n- first\n- second\n\n> note\n\n```go\n", "fmt.Println(42)\n```\n\n|file|state|\n|---|---|\n|main.go|ready|"} {
			if !yield(llm.CompletionChunk{Content: s}, nil) {
				break
			}
		}
	}
}

type screen struct {
	t       *testing.T
	v       *window.View
	r       *f.Renderer
	elapsed time.Duration
}

func openScreen(t *testing.T, launch session.Launch) *screen {
	t.Helper()
	v, err := ui.NewSessions(launch, "Codex / gpt-6-luna", "")
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.NewRenderer(1280, 830, 1, v.Theme)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	t.Cleanup(v.UI.Close)
	t.Cleanup(v.Close)
	v.UI.MeasureWidget = r.MeasureWidget
	s := &screen{t: t, v: v, r: r}
	s.frames(5)
	return s
}
func (s *screen) frames(n int) {
	s.t.Helper()
	for range n {
		s.elapsed += time.Second / 30
		if err := s.v.Layout(1280, 830); err != nil {
			s.t.Fatal(err)
		}
		s.v.Update()
		s.v.UI.Flush()
		s.v.UI.Update(s.elapsed)
		if err := s.v.UI.Layout(f.Rect{W: 1280, H: 830}); err != nil {
			s.t.Fatal(err)
		}
	}
}
func (s *screen) click(id string) {
	s.t.Helper()
	b, ok := s.v.UI.Bounds(id)
	if !ok || b.W < 8 || b.H < 8 || !s.v.UI.Visible(id) {
		s.t.Fatalf("missing %s: %v", id, b)
	}
	x, y := b.X+6, b.Y+8
	s.v.UI.PointerDown(x, y)
	s.v.UI.PointerUp(x, y)
	s.frames(4)
}
func (s *screen) wait() {
	s.t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for s.v.NextUpdate() >= 0 {
		s.frames(1)
		if time.Now().After(deadline) {
			s.t.Fatal("window didn't settle")
		}
	}
	s.frames(3)
}
func (s *screen) capture(name string) {
	s.t.Helper()
	viewport := s.v.UI.Viewport
	s.v.UI.DrawViewport(s.r, viewport)
	if dir := os.Getenv("ZARLCODE_PREVIEW_DIR"); dir != "" {
		file, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			s.t.Fatal(err)
		}
		defer file.Close()
		pixels := s.r.Image()
		rect := pixels.Bounds()
		rect.Max.X, rect.Max.Y = int(viewport.W), int(viewport.H)
		if err := png.Encode(file, pixels.SubImage(rect)); err != nil {
			s.t.Fatal(err)
		}
	}
}
func (s *screen) text(id string) string {
	for _, v := range s.v.UI.Inspect() {
		if v.ID == id {
			return v.Text
		}
	}
	return ""
}
func (s *screen) accessible() string {
	var b strings.Builder
	for _, node := range s.v.UI.AccessibilityTree() {
		b.WriteString(node.Name)
		b.WriteByte('\n')
	}
	return b.String()
}
func sessionLaunch(t *testing.T, model llm.Provider) session.Launch {
	t.Helper()
	root := t.TempDir()
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	settings := engine.NewSettings(store, nil, nil, root)
	for _, key := range []string{prefs.KeyDecomposeJudge, prefs.KeyPlanFirst, prefs.KeyEnableWeb, prefs.KeyEnableMCP, prefs.KeyEnableComputer, prefs.KeySpawnEnabled} {
		if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, key, "off"); err != nil {
			t.Fatal(err)
		}
	}
	return session.Launch{Root: root, Store: store, Prepare: func(context.Context, string) (*engine.Settings, engine.TargetUpdate, error) {
		return engine.NewSettings(store, nil, nil, root), engine.TargetUpdate{Provider: model, Spec: engine.ProviderSpec{Name: "fixture", Model: "fixture"}, Window: 128000}, nil
	}}
}
func TestStartResume(t *testing.T) {
	model := sessionModel{inputs: make(chan []llm.Message, 6)}
	launch := sessionLaunch(t, model)
	s := openScreen(t, launch)
	if !s.v.UI.Visible("start-page") || s.v.UI.Visible("conversation") {
		t.Fatal("launch screen not isolated")
	}
	s.click("skip")
	s.click("home")
	s.click("start-prompt")
	s.v.UI.TextInput("Inspect recovery")
	s.frames(2)
	s.click("start-new")
	s.wait()
	if len(model.inputs) != 1 {
		t.Fatal("first prompt not submitted", s.text("state"))
	}
	<-model.inputs
	s.capture("desktop-response")
	rows, err := launch.Store.ListSessionSummaries(t.Context(), launch.Root)
	if err != nil || len(rows) != 1 {
		t.Fatalf("saved %d sessions: %v, status %s", len(rows), err, s.text("state"))
	}
	before, err := launch.Store.GetSessionResumeState(t.Context(), rows[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	other := launch
	other.Root = t.TempDir()
	if _, _, err := session.Resume(t.Context(), other, rows[0].ID); !errors.Is(err, engine.ErrSavedSessionWorkspace) {
		t.Fatalf("workspace validation: %v", err)
	}
	resumed := openScreen(t, launch)
	resumed.capture("desktop-start")
	resumed.click("recent")
	resumed.wait()
	if resumed.v.UI.Visible("start-page") || resumed.text("title") != "Inspect recovery" || len(model.inputs) != 0 {
		t.Fatal("resume didn't restore without provider call", resumed.text("start-status"), resumed.text("title"))
	}
	resumed.capture("desktop-restored")
	rendered := resumed.accessible()
	if !strings.Contains(rendered, "Summary") || strings.Contains(rendered, "## Summary") || strings.Contains(rendered, "**bold**") || !strings.Contains(rendered, "fmt.Println(42)") {
		t.Fatalf("markdown: %.500s", rendered)
	}
	resumed.click("draft")
	resumed.v.UI.TextInput("Follow up")
	resumed.frames(2)
	resumed.click("send")
	resumed.wait()
	if len(model.inputs) != 1 {
		t.Fatal("missing follow-up")
	}
	req := <-model.inputs
	var found bool
	for _, m := range req {
		if m.Role == llm.RoleAssistant && strings.Contains(m.Content, "**bold**") {
			found = true
		}
	}
	if !found {
		t.Fatal("model did not receive the original Markdown context")
	}
	rows, err = launch.Store.ListSessionSummaries(t.Context(), launch.Root)
	if err != nil || len(rows) != 2 {
		t.Fatal("missing new continuation", len(rows), err)
	}
	after, err := launch.Store.GetSessionResumeState(t.Context(), before.Session.ID)
	if err != nil || before.ContentVersion != after.ContentVersion {
		t.Fatal("source session changed", err)
	}

	// The source remains in storage, not as a second choice for this thread.
	resumed.click("home")
	if got := strings.Count(resumed.accessible(), "Inspect recovery"); got != 1 {
		t.Errorf("open continuation listed %d times: %s", got, resumed.accessible())
	}
	reopened := openScreen(t, launch)
	if got := strings.Count(reopened.accessible(), "Inspect recovery"); got != 1 {
		t.Errorf("saved continuation listed %d times: %s", got, reopened.accessible())
	}
	reopened.click("recent")
	reopened.wait()
	if !strings.Contains(reopened.accessible(), "Follow up") {
		t.Fatal("picker did not restore the continuation", reopened.accessible())
	}

	// An independent conversation can legitimately have the same title.
	sibling := openScreen(t, launch)
	sibling.click("start-prompt")
	sibling.v.UI.TextInput("Inspect recovery")
	sibling.frames(2)
	sibling.click("start-new")
	sibling.wait()
	both := openScreen(t, launch)
	if got := strings.Count(both.accessible(), "Inspect recovery"); got != 2 {
		t.Errorf("expected two independent histories, got %d: %s", got, both.accessible())
	}
}

func TestStartRecoversLegacyFileCountWithoutWriting(t *testing.T) {
	launch := sessionLaunch(t, sessionModel{inputs: make(chan []llm.Message, 1)})
	reducer := transcript.NewReducer()
	for _, event := range []any{
		transcript.TurnStarted{TurnID: "turn"},
		transcript.DiffAdded{TurnID: "turn", Path: "a.go", Diff: "+old"},
		transcript.DiffAdded{TurnID: "turn", Path: "b.go", Diff: "+second"},
		transcript.DiffAdded{TurnID: "turn", Path: "a.go", Diff: "+latest"},
		transcript.TurnFinished{TurnID: "turn"},
	} {
		if _, err := reducer.Apply(event); err != nil {
			t.Fatal(err)
		}
	}
	thread := reducer.Thread()
	record := db.SessionRecord{ID: "legacy-diffs", Workspace: launch.Root, Label: "Legacy diffs", Model: "fixture", CreatedAt: time.Now()}
	update, err := engine.TranscriptUpdate(record, 0, thread)
	if err != nil {
		t.Fatal(err)
	}
	if err := launch.Store.CommitCompletedTurn(t.Context(), record, update); err != nil {
		t.Fatal(err)
	}
	missing := db.SessionRecord{ID: "missing-history", Workspace: launch.Root, Label: "Missing history", Model: "fixture", CreatedAt: time.Now().Add(-time.Second)}
	if err := launch.Store.SaveSession(t.Context(), missing); err != nil {
		t.Fatal(err)
	}
	before, err := launch.Store.GetSessionResumeState(t.Context(), record.ID)
	if err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	labels := s.accessible()
	if !strings.Contains(labels, "Legacy diffs, 2 files") || !strings.Contains(labels, "Missing history, ? files") {
		t.Fatalf("legacy count labels: %s", labels)
	}
	after, err := launch.Store.GetSessionResumeState(t.Context(), record.ID)
	if err != nil || after.ContentVersion != before.ContentVersion || after.Session.ChangedFileCount != 0 {
		t.Fatalf("recovery wrote original row: %v", err)
	}
}
