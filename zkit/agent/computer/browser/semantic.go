package browser

import "github.com/zarldev/zarlmono/zkit/agent/computer"

// SemanticRequest selects semantic browser fields without requesting a screenshot.
type SemanticRequest struct {
	IncludeTargets bool `json:"include_targets,omitempty"`
	IncludeText    bool `json:"include_text,omitempty"`
	IncludeRaw     bool `json:"include_raw,omitempty"`
}

// SemanticObservation is a screenshot-free snapshot of a browser surface.
type SemanticObservation struct {
	Surface       computer.SurfaceInfo        `json:"surface"`
	FocusedTarget *computer.TargetDescriptor  `json:"focused_target,omitempty"`
	Targets       []computer.TargetDescriptor `json:"targets,omitempty"`
	VisibleText   string                      `json:"visible_text,omitempty"`
	Raw           map[string]any              `json:"raw,omitempty"`
}

// RenderKind identifies semantic observations to the computer renderer.
func (SemanticObservation) RenderKind() computer.RenderKind {
	return computer.RenderKinds.SEMANTIC
}
