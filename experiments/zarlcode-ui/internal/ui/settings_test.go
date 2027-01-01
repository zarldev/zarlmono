package ui_test

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestProviderSelectionAppliesToNextSession(t *testing.T) {
	model := sessionModel{inputs: make(chan []llm.Message, 2)}
	launch := sessionLaunch(t, model)
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("original target")
	s.frames(2)
	s.click("start-new")
	s.wait()
	previous := s.text("active-model")
	s.click("settings")
	s.click("use-anthropic")
	if s.text("settings-title") != "Models & routing" {
		t.Fatal("provider selection did not route to model settings")
	}
	s.click("setting-model")
	u := s.v.UI
	if err := u.KeyDownWithModifiers(f.KeyA, f.Modifiers{Control: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyA, false)
	u.TextInput("test-model")
	s.frames(2)
	s.click("settings-apply")
	if got := s.text("settings-target"); got != "anthropic / test-model" {
		t.Fatalf("selected route %q, notice: %q", got, s.text("settings-notice"))
	}
	s.click("settings-back")
	if got := s.text("active-model"); got != previous {
		t.Fatalf("existing session changed %q to %q", previous, got)
	}
	s.click("new")
	if got := s.text("active-model"); got != "anthropic / test-model" || len(model.inputs) != 1 {
		t.Fatalf("next route %q, requests %d", got, len(model.inputs))
	}
}

func TestSettingsReviewAndScope(t *testing.T) {
	launch := sessionLaunch(t, sessionModel{})
	svc := prefs.NewService(launch.Store, nil, launch.Root)
	if err := svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyMaxIterations, "57"); err != nil {
		t.Fatal(err)
	}
	s := openScreen(t, launch)
	u := s.v.UI
	s.click("start-settings")
	if got := s.text("settings-workspace"); got != filepath.Base(launch.Root) {
		t.Fatalf("scope owner = %q", got)
	}
	s.click("scope-global")
	if s.text("settings-workspace") != "Global defaults" {
		t.Fatal("scope was not updated", s.accessible())
	}
	s.click("scope-workspace")
	s.click("settings-search")
	u.TextInput("startup skip")
	s.frames(3)
	if !u.Visible("settings-skip-start") || u.Visible("settings-review") {
		t.Fatal("immediate preference not searchable", s.accessible())
	}
	s.click("settings-clear")
	if u.Focused() != "settings-search" || s.text("settings-search") != "" {
		t.Fatal("clear should return to an empty search")
	}
	u.TextInput("max_iterations")
	s.frames(3)
	s.click("reset-max_iterations")
	s.click("scope-global")
	if s.text("settings-workspace") != filepath.Base(launch.Root) || !strings.Contains(s.text("settings-notice"), "discard") {
		t.Fatal("scope changed while editing", s.accessible())
	}
	s.click("settings-review")
	if s.text("settings-title") != "Pending changes" || !strings.HasPrefix(s.text("origin-max_iterations"), "reset") || u.Visible("setting-model") || u.Visible("use-openai-codex") {
		t.Fatal("review did not isolate staged reset", s.accessible())
	}
	s.capture("settings-review")
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	if s.text("settings-search") != "max_iterations" || s.text("settings-title") != "Search results" || !strings.HasPrefix(s.text("origin-max_iterations"), "reset") {
		t.Fatal("leaving review lost the search or staged reset", s.accessible())
	}
	s.click("settings-review")
	s.click("settings-discard")
	if s.text("settings-search") != "max_iterations" {
		t.Fatal("discard did not return to the original search")
	}
	if s.text("setting-max_iterations") != "57" || u.Visible("settings-review") {
		t.Fatal("discard did not restore saved override", s.accessible())
	}
}

func TestSettingsReviewReturnsToResults(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, sessionModel{}))
	u := s.v.UI
	s.click("start-settings")
	s.click("settings-search")
	u.TextInput("max_iterations")
	s.frames(3)
	s.click("setting-max_iterations")
	pressCommandKey(t, s, f.KeyA, f.Modifiers{Control: true})
	u.TextInput("57")
	s.frames(2)
	s.click("settings-clear")
	u.TextInput("model")
	s.frames(3)
	if err := u.ScrollTo("settings-scroll", 0, 175); err != nil {
		t.Fatal(err)
	}
	s.frames(2)
	list, _ := u.Lookup("settings-scroll")
	before := list.ScrollY
	if before <= 0 {
		t.Fatal("expected scrollable search results")
	}
	for _, action := range []string{"settings-review", "settings-back", "settings-apply"} {
		s.click("settings-review")
		if s.text("settings-search") != "" || s.text("setting-max_iterations") != "57" {
			t.Fatal("review should include edits outside the search", s.accessible())
		}
		s.click(action)
		results, _ := u.Lookup("settings-scroll")
		if !u.Visible("settings-view") || s.text("settings-search") != "model" || results.ScrollY != before {
			t.Fatalf("%s: query %q offset %v, want model at %v", action, s.text("settings-search"), results.ScrollY, before)
		}
	}
	if u.Visible("settings-review") {
		t.Fatal("Apply left pending changes")
	}
}

func TestSettingsView(t *testing.T) {
	launch := sessionLaunch(t, sessionModel{})
	s := openScreen(t, launch)
	u := s.v.UI
	s.click("start-settings")
	if !u.Visible("settings-view") || u.Visible("start-page") || u.Visible("workbench") || !u.Visible("use-openai-codex") {
		t.Fatalf("settings not loaded: %s\n%.800s", s.text("settings-notice"), s.accessible())
	}
	s.capture("settings-providers")
	for i, heading := range []string{"Providers", "Models & routing", "Response", "Context & limits", "Agents", "Tools & processes", "Guardrails", "Web & browser", "MCP servers", "Desktop", "Diagnostics & updates"} {
		s.click("category-" + strconv.Itoa(i))
		if s.text("settings-title") != heading || !u.Visible("settings-scroll") {
			t.Fatalf("category %d: title=%q notice=%q", i, s.text("settings-title"), s.text("settings-notice"))
		}
	}
	s.click("category-1")
	s.capture("settings-models")
	s.click("settings-search")
	u.TextInput("max_iterations")
	s.frames(3)
	if s.text("settings-title") != "Search results" || !u.Visible("setting-max_iterations") {
		t.Fatalf("search: %s %s", s.text("settings-title"), s.text("settings-notice"))
	}
	s.capture("settings-search")
	s.click("setting-max_iterations")
	if err := u.KeyDownWithModifiers(f.KeyA, f.Modifiers{Control: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyA, false)
	u.TextInput("57")
	s.frames(3)
	if err := u.SetSelection("setting-max_iterations", 0, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.v.Layout(640, 540); err != nil {
		t.Fatal(err)
	}
	u.Flush()
	u.Update(s.elapsed)
	if err := u.Layout(f.Rect{W: 640, H: 540}); err != nil {
		t.Fatal(err)
	}
	if anchor, caret, ok := u.Selection("setting-max_iterations"); !ok || anchor != 0 || caret != 1 || u.Focused() != "setting-max_iterations" {
		t.Fatalf("compact reflow lost selection: %d %d, focus %q", anchor, caret, u.Focused())
	}
	if s.text("setting-max_iterations") != "57" || s.text("settings-review") != "Review (1)" {
		t.Fatal("compact reflow lost pending change", s.accessible())
	}
	s.capture("settings-compact")
	s.frames(3)
	s.click("settings-apply")
	svc := prefs.NewService(launch.Store, nil, launch.Root)
	got, err := svc.GetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyMaxIterations)
	if err != nil || got.Value != "57" {
		t.Fatalf("apply = %q, %v notice=%q", got.Value, err, s.text("settings-notice"))
	}
	s.click("settings-back")
	if !u.Visible("start-page") || u.Visible("settings-view") {
		t.Fatal("back didn't return to launcher")
	}
	s.click("skip")
	s.click("draft")
	u.TextInput("keep me")
	s.frames(3)
	if err := u.KeyDownWithModifiers(f.KeyComma, f.Modifiers{Control: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyComma, false)
	s.frames(3)
	if !u.Visible("settings-view") || u.Visible("draft") {
		t.Fatal("shortcut didn't open full view")
	}
	s.click("category-3")
	s.click("reset-max_iterations")
	u.KeyDown(f.KeyEscape, false)
	u.KeyUp(f.KeyEscape, false)
	s.frames(4)
	if !u.Visible("draft") || !strings.Contains(s.text("draft"), "keep me") {
		t.Fatalf("lost draft: %q", s.text("draft"))
	}
	s.click("settings")
	s.click("settings-discard")
	if s.text("setting-max_iterations") != "57" {
		t.Fatal("discard lost persisted setting", s.text("setting-max_iterations"))
	}
	// On short/narrow windows all headings are available via the selector.
	if err := s.v.Layout(640, 540); err != nil {
		t.Fatal(err)
	}
	u.Flush()
	u.Update(s.elapsed)
	if err := u.Layout(f.Rect{W: 640, H: 540}); err != nil {
		t.Fatal(err)
	}
	if !u.Visible("settings-category") || u.Visible("category-0") {
		t.Fatal("narrow layout lost its category picker")
	}
	if !u.FocusWidget("setting-max_iterations") {
		t.Fatal("cannot reach a lower setting by keyboard")
	}
	for _, id := range []string{"settings-back", "settings-apply", "scope-workspace", "settings-category", "setting-max_iterations"} {
		if b, ok := u.Bounds(id); !ok || b.W < 20 || b.X < 0 || b.X+b.W > 641 || b.Y+b.H > 541 {
			t.Errorf("%s outside narrow window: %v", id, b)
		}
	}
}
