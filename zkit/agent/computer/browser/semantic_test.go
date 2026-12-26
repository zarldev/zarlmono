package browser_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/computer"
	"github.com/zarldev/zarlmono/zkit/agent/computer/browser"
	"github.com/zarldev/zarlmono/zkit/agent/computer/render"
)

func assertSemanticRender(t *testing.T, session *browser.Session, chromePath string) {
	t.Helper()
	semanticReq := browser.SemanticRequest{IncludeTargets: true, IncludeText: true, IncludeRaw: true}
	first, err := session.ObserveSemantic(t.Context(), semanticReq)
	if err != nil {
		t.Fatalf("ObserveSemantic: %v", err)
	}
	if first.Value.RenderKind() != computer.RenderKinds.SEMANTIC || first.Value.Surface.Kind != computer.SurfaceKinds.BROWSER {
		t.Errorf("semantic kinds = %v, %v", first.Value.RenderKind(), first.Value.Surface.Kind)
	}
	if first.Value.Surface.Title != "Browser contract" || !strings.Contains(first.Value.Surface.URL, "#done") ||
		!strings.Contains(first.Value.VisibleText, "Submitted: Adax") {
		t.Errorf("semantic state = %#v, want fixture title, URL and visible text", first.Value)
	}
	if first.Value.Raw["ready_state"] != "complete" {
		t.Errorf("semantic ready state = %v, want complete", first.Value.Raw["ready_state"])
	}
	assertTarget(t, computer.Observation{Targets: first.Value.Targets}, "#name", "textbox", "Name", "Adax")
	if first.Source == "" || first.Sequence == 0 || first.CapturedAt.IsZero() {
		t.Errorf("semantic provenance = source %q, sequence %d, at %v", first.Source, first.Sequence, first.CapturedAt)
	}
	if err := session.Apply(t.Context(), computer.ActionRequest{
		Action: computer.Action{Kind: computer.ActionKinds.FILL, Target: &computer.TargetRef{ID: "#name"}, Value: "fast"},
	}); err != nil {
		t.Fatalf("apply without readback: %v", err)
	}
	minimal, err := session.ObserveSemantic(t.Context(), browser.SemanticRequest{})
	if err != nil {
		t.Fatalf("ObserveSemantic minimal: %v", err)
	}
	if minimal.Value.FocusedTarget == nil || minimal.Value.FocusedTarget.Value != "fast" {
		t.Fatalf("focused target after Apply = %+v", minimal.Value.FocusedTarget)
	}
	if minimal.Source != first.Source || minimal.Sequence != first.Sequence+1 {
		t.Errorf("subsequent capture provenance = source %q sequence %d, after %q %d", minimal.Source, minimal.Sequence, first.Source, first.Sequence)
	}
	if minimal.Value.VisibleText != "" || minimal.Value.Targets != nil || minimal.Value.Raw != nil {
		t.Errorf("unrequested semantic fields = %#v", minimal.Value)
	}
	encoded, err := json.Marshal(first.Value)
	if err != nil {
		t.Fatalf("marshal semantic observation: %v", err)
	}
	if strings.Contains(string(encoded), "screenshot") {
		t.Errorf("semantic wire contains screenshot: %s", encoded)
	}

	captureSemantic := render.New().Render[browser.SemanticRequest, browser.SemanticObservation]
	rendered, err := captureSemantic(t.Context(), session.ObserveSemantic, semanticReq)
	if err != nil {
		t.Fatalf("Render semantic: %v", err)
	}
	if rendered.Value.RenderKind() != computer.RenderKinds.SEMANTIC || rendered.Source != first.Source ||
		rendered.Sequence <= minimal.Sequence || rendered.ObservationID == 0 || rendered.CapturedAt.IsZero() {
		t.Errorf("rendered semantic capture = %#v", rendered)
	}

	other, err := browser.New(t.Context(), browser.WithChromePath(chromePath), browser.WithActionTimeout(5*time.Second))
	if err != nil {
		t.Fatalf("New second session: %v", err)
	}
	t.Cleanup(func() { _ = other.Close() })
	otherCapture, err := other.ObserveSemantic(t.Context(), browser.SemanticRequest{})
	if err != nil {
		t.Fatalf("ObserveSemantic second session: %v", err)
	}
	if otherCapture.Source == first.Source || otherCapture.Source == "" || otherCapture.Sequence != 1 {
		t.Errorf("second session provenance = source %q sequence %d, first source %q", otherCapture.Source, otherCapture.Sequence, first.Source)
	}
}
