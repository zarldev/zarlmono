package ui_test

import (
	"context"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/backends"
)

func TestModelPickerRoutesAnIdleConversation(t *testing.T) {
	model := sessionModel{inputs: make(chan []llm.Message, 1)}
	launch := sessionLaunch(t, model)
	provider := backends.DefaultBuiltinName.String()
	choice := prefs.ModelSelection{Provider: provider, Model: "fixture-target-alias"}
	svc := prefs.NewService(launch.Store, nil, launch.Root)
	if err := svc.SetModelSelection(t.Context(), prefs.ScopeWorkspace, choice); err != nil {
		t.Fatal(err)
	}
	prepare := launch.Prepare
	launch.Prepare = func(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		settings, target, err := prepare(ctx, root)
		target.Spec.Name, target.Spec.Model = provider, "fixture-start-model"
		return settings, target, err
	}
	s := openScreen(t, launch)
	u := s.v.UI
	s.click("skip")
	s.click("active-model")
	if !u.Visible("model-picker") || !strings.Contains(s.text("model-picker-status"), "first turn") {
		t.Fatalf("unopened thread: visible = %v, status = %q", u.Visible("model-picker"), s.text("model-picker-status"))
	}
	if !u.Visible("model-settings") {
		t.Fatal("picker does not offer settings for a new conversation")
	}
	pressCommandKey(t, s, f.KeyEscape, f.Modifiers{})
	s.click("draft")
	u.TextInput("Keep this history")
	s.frames(2)
	s.click("send")
	s.wait()
	if len(model.inputs) != 1 || s.text("active-model") != provider+" / fixture-start-model" {
		t.Fatalf("initial model = %q; fixture requests = %d", s.text("active-model"), len(model.inputs))
	}
	s.click("draft")
	u.TextInput("/model")
	s.frames(2)
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Control: true})
	if !u.Visible("model-picker") || u.Focused() != "model-choices::input" {
		t.Fatalf("/model did not open searchable picker; focus = %q", u.Focused())
	}
	u.TextInput(choice.Model)
	s.frames(3)
	state, err := u.CommandState("model-choices")
	if err != nil || len(state.VisibleIDs) != 1 {
		t.Fatalf("resolved model search = %v, %v", state.VisibleIDs, err)
	}
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{})
	s.wait()
	if u.Visible("model-picker") || s.text("active-model") != provider+" / "+choice.Model {
		t.Fatalf("switch not applied; model = %q, status = %q", s.text("active-model"), s.text("model-picker-status"))
	}
	if len(model.inputs) != 1 || !strings.Contains(s.accessible(), "Keep this history") {
		t.Fatal("switch called the model or lost visible history")
	}
	s.click("new")
	if got := s.accessible(); !strings.Contains(got, "Keep this history, "+provider+" / "+choice.Model) {
		t.Fatalf("sidebar lost the other session's selected model: %s", got)
	}
	if got := s.text("active-model"); got != "Codex / gpt-6-luna" {
		t.Fatalf("new conversation default changed: %q", got)
	}
}
