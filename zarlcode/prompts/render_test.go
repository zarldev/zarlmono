package prompts_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/prompts"
)

func TestRender_SelfModGating(t *testing.T) {
	base := prompts.Data{
		WorkspaceRoot: "/repo",
		Tools:         []prompts.ToolInfo{{Name: "read", Description: "read a file"}},
	}

	lean, err := prompts.Render("system", prompts.System, base)
	if err != nil {
		t.Fatal(err)
	}
	// Eval / no-self-mod-tools render: none of the self-modification material.
	for _, banned := range []string{"new_tool", "Extending yourself", "prompt.override.md"} {
		if strings.Contains(lean, banned) {
			t.Errorf("lean render should not contain %q (SelfMod=false)", banned)
		}
	}

	rich := base
	rich.CanAuthorTool = true
	rich.SelfMod = true
	full, err := prompts.Render("system", prompts.System, rich)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"You are zarlcode", "new_tool", "Extending yourself", "preferences.md"} {
		if !strings.Contains(full, want) {
			t.Errorf("SelfMod render missing %q", want)
		}
	}
}

func TestRender_AuthorAndRegisterToolGating(t *testing.T) {
	base := prompts.Data{WorkspaceRoot: "/repo"}

	registerOnly := base
	registerOnly.CanRegisterTool = true
	registerOnly.SelfMod = true
	out, err := prompts.Render("system", prompts.System, registerOnly)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Use `new_tool`") || strings.Contains(out, "Author a reusable tool") {
		t.Fatalf("register-only render advertised authoring:\n%s", out)
	}
	if !strings.Contains(out, "registration tool is available") {
		t.Fatalf("register-only render missing registration guidance:\n%s", out)
	}

	author := base
	author.CanAuthorTool = true
	author.SelfMod = true
	out, err = prompts.Render("system", prompts.System, author)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Use `new_tool`") || !strings.Contains(out, "Author a reusable tool") {
		t.Fatalf("author render missing new_tool guidance:\n%s", out)
	}
}

func TestRender_UserPreferencesAreLiteralAndBeforeWorkspaceInstructions(t *testing.T) {
	d := prompts.Data{
		WorkspaceRoot:   "/repo",
		UserPreferences: "Prefer {{.WorkspaceRoot}} literally.",
		InstructionDocs: []prompts.InstructionDoc{
			{Path: "AGENTS.md", Content: "Workspace rule."},
		},
	}
	out, err := prompts.Render("system", "Body for {{.WorkspaceRoot}}.", d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Body for /repo.", "# User preferences", "Prefer {{.WorkspaceRoot}} literally.", "# Workspace instructions", "Workspace rule."} {
		if !strings.Contains(out, want) {
			t.Fatalf("render missing %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "# User preferences") > strings.Index(out, "# Workspace instructions") {
		t.Fatalf("preferences should render before workspace instructions:\n%s", out)
	}
}

func TestRender_PlanningGating(t *testing.T) {
	base := prompts.Data{WorkspaceRoot: "/repo"}

	off, err := prompts.Render("system", prompts.System, base)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(off, "update_plan") {
		t.Errorf("Planning=false render should not mention update_plan")
	}

	base.Planning = true
	on, err := prompts.Render("system", prompts.System, base)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"update_plan",
		"leave the plan truthful before finishing",
		"mark done steps `completed`",
	} {
		if !strings.Contains(on, want) {
			t.Errorf("Planning=true render missing %q", want)
		}
	}
}

func TestRender_CommonOperatingCoreAlwaysPresent(t *testing.T) {
	// The load-bearing operating discipline must render in BOTH the lean
	// (eval) and rich (TUI) shapes — this is the content the anti-drift
	// guarantee is about.
	for _, authorTool := range []bool{false, true} {
		d := prompts.Data{WorkspaceRoot: "/repo", CanAuthorTool: authorTool, SelfMod: authorTool}
		out, err := prompts.Render("system", prompts.System, d)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"Handle simple tasks directly",
			"Host-generated historical excerpts", // compaction input attribution
			"spill path",                         // tool-result truncation behaviour
			"through the tool interface",         // tools come via the API, not enumerated in the prompt
			"one clear action",                   // local-model-friendly call discipline
			"/repo",                              // workspace root interpolation
		} {
			if !strings.Contains(out, want) {
				t.Errorf("CanAuthorTool=%v render missing core content %q", authorTool, want)
			}
		}
	}
}

func TestOrchestrationCapabilities(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		program, spawn bool
	}{
		{name: "neither"},
		{name: "program", program: true},
		{name: "spawn", spawn: true},
		{name: "both", program: true, spawn: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := prompts.Data{WorkspaceRoot: "/repo", ProgrammaticTools: tc.program, Subagents: tc.spawn}
			for _, body := range []string{prompts.System, prompts.SystemCompact, prompts.Plan} {
				out, err := prompts.Render("policy", body, data)
				if err != nil {
					t.Fatal(err)
				}
				for phrase, want := range map[string]bool{"`program`": tc.program, "`agent_spawn`": tc.spawn, "`agent_await`": tc.spawn} {
					if strings.Contains(out, phrase) != want {
						t.Errorf("%q presence: want %t in %.40s", phrase, want, body)
					}
				}
				if strings.Contains(out, "ONE `program` invocation") != tc.program || strings.Contains(out, "one clear action per call") == tc.program {
					t.Error("shared call guidance contradicts the program roster")
				}
				if body == prompts.Plan {
					if strings.Contains(out, "Use `agent_spawn` for larger independent") || !strings.Contains(out, "Never write code") {
						t.Error("Plan lost its read-only boundary")
					}
					continue
				}
				if strings.Contains(out, "Use `program` by default") != tc.program || strings.Contains(out, "Use `agent_spawn` for larger independent") != tc.spawn {
					t.Error("Build defaults differ from capabilities")
				}
			}
		})
	}
}

func TestRender_CompactPromptRetainsInvariantsAndSizeGate(t *testing.T) {
	t.Parallel()

	data := prompts.Data{
		WorkspaceRoot:     "/repo",
		CanAuthorTool:     true,
		Planning:          true,
		ProgrammaticTools: true,
	}
	standard, err := prompts.Render("standard", prompts.System, data)
	if err != nil {
		t.Fatal(err)
	}
	compact, err := prompts.Render("compact", prompts.SystemCompact, data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"BUILD MODE",
		"/repo",
		"User updates override",
		"Inspect relevant files",
		"Preserve user work",
		"narrowest relevant verification",
		"program` owns read/search/catalogue",
		"list/load tools",
		"update_plan",
		"sudo -A",
		"plain text",
		"offered means available",
		"absent means unavailable",
		"schema/description overrides prompt memory",
	} {
		if !strings.Contains(compact, want) {
			t.Errorf("compact prompt missing invariant %q", want)
		}
	}
	if got, limit := len(compact), len(standard)*65/100; got > limit {
		t.Errorf("compact prompt bytes = %d, want <= %d (35%% reduction from %d)", got, limit, len(standard))
	}
}

func TestRender_WorkspaceInstructionsTail(t *testing.T) {
	d := prompts.Data{
		WorkspaceRoot:   "/repo",
		InstructionDocs: []prompts.InstructionDoc{{Path: "AGENTS.md", Content: "Run tests."}},
	}
	out, err := prompts.Render("system", prompts.System, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Workspace instructions", "## AGENTS.md", "Run tests."} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing workspace-instruction content %q", want)
		}
	}
}

func TestRender_LazyContextGuidance(t *testing.T) {
	d := prompts.Data{WorkspaceRoot: "/repo"}
	out, err := prompts.Render("system", prompts.System, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lazy context", "list/load tools", "do not read catalogue bodies", "re-read the changed content"} {
		if !strings.Contains(out, want) {
			t.Errorf("system prompt missing lazy-context guidance %q", want)
		}
	}

	out, err = prompts.Render("plan", prompts.Plan, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lazy context", "list/load tools", "do not read catalogue bodies", "verification"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan prompt missing lazy-context guidance %q", want)
		}
	}
}

func TestProgramGuidanceFollowsWorkflowAndRoster(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body       string
		bash, edit, plan bool
	}{
		{name: "build", body: prompts.System, bash: true, edit: true},
		{name: "compact", body: prompts.SystemCompact, bash: true},
		{name: "edit only", body: prompts.System, edit: true},
		{name: "direct shell only", body: prompts.SystemCompact},
		{name: "plan with stable roster", body: prompts.Plan, bash: true, edit: true, plan: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := prompts.Render(tc.name, tc.body, prompts.Data{
				ProgrammaticTools: true,
				Tools:             []prompts.ToolInfo{{Name: "bash"}, {Name: "program", ForegroundBash: tc.bash, AnchorEdit: tc.edit}},
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, phrase := range []string{"independent reads", "results stay in input order", "check `ok`", "Never batch edits"} {
				if !strings.Contains(out, phrase) {
					t.Errorf("missing guidance %q", phrase)
				}
			}
			if strings.Contains(out, "[exit 0]") != (tc.bash && !tc.plan) {
				t.Error("shell status guidance disagrees with the active workflow or roster")
			}
			for _, phrase := range []string{
				"prefer one `call_many` for independent foreground checks",
				"Run long checks directly with standalone `bash`",
				"runs the entire list in order",
				"Standalone or background commands stay direct",
				"For dependencies use separate `bash(command)` calls",
			} {
				if strings.Contains(out, phrase) != (tc.bash && !tc.plan) {
					t.Errorf("shell guidance %q disagrees with the active workflow or roster", phrase)
				}
			}
			if strings.Contains(out, `call("edit", args)`) != (tc.edit && !tc.plan) {
				t.Error("nested edit guidance disagrees with the active workflow or roster")
			}
		})
	}
}

func TestRender_ProgrammaticToolsGuidance(t *testing.T) {
	base := prompts.Data{WorkspaceRoot: "/repo"}
	without, err := prompts.Render("system", prompts.System, base)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(without, "program` replaces") {
		t.Fatal("programmatic guidance rendered without ProgrammaticTools")
	}
	base.ProgrammaticTools = true
	with, err := prompts.Render("system", prompts.System, base)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"program` replaces", "Keep `bash` for real shell work", "Keep `edit`/`write`"} {
		if !strings.Contains(with, want) {
			t.Errorf("system prompt missing programmatic guidance %q", want)
		}
	}
	plan, err := prompts.Render("plan", prompts.Plan, base)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"program` replaces", "read-only investigation fan-out", "An advertised shell does not grant permission"} {
		if !strings.Contains(plan, want) {
			t.Errorf("plan prompt missing programmatic guidance %q", want)
		}
	}
}

func TestRender_PhaseOneOperatingPolicy(t *testing.T) {
	buildPrompts := []struct {
		name string
		body string
	}{
		{name: "compact", body: prompts.SystemCompact},
		{name: "standard", body: prompts.System},
	}
	for _, tt := range buildPrompts {
		t.Run(tt.name, func(t *testing.T) {
			out, err := prompts.Render(tt.name, tt.body, prompts.Data{WorkspaceRoot: "/repo"})
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				"inspect-only unless the user asks for changes",
				"reversible local work implied by the request",
				"destructive actions",
				"external",
				"security-sensitive changes",
				"material scope expansion",
				"batch independent reads",
				"status checks",
				"dependent calls",
				"mutations sequentially",
				"current external facts",
				"exact",
				"relevant name",
				"Do not make unrelated",
				"fixes, optimizations, documentation changes, or tests",
				"perform it before answering or state the blocker",
				"caveats, blockers, or remaining work",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("render missing phase-one policy %q", want)
				}
			}
		})
	}

	plan, err := prompts.Render("plan", prompts.Plan, prompts.Data{WorkspaceRoot: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Only read-only investigation",
		"plan artifacts are permitted",
		"Batch independent reads",
		"searches when supported",
		"current external facts matter",
		"exact",
		"relevant name",
		"destructive actions, external",
		"security-sensitive changes, or material scope expansion",
		"Only read-only investigation and writes to",
		"Tool visibility does not widen authority",
		"use offered tools only for",
		"read-only investigation, plan-artifact writes, or the host-owned `set_mode` control",
		"No approval dialog, confirmation",
		"Explicit plan-only",
		"A mode change never grants additional authority",
		"workspace mutation remain blocked at dispatch",
	} {
		if !strings.Contains(plan, want) {
			t.Errorf("plan render missing aligned phase-one policy %q", want)
		}
	}
}

func TestHasTool(t *testing.T) {
	tools := []prompts.ToolInfo{{Name: "read"}, {Name: "update_plan"}}
	if !prompts.HasTool(tools, "update_plan") {
		t.Error("HasTool should find update_plan")
	}
	if prompts.HasTool(tools, "new_tool") {
		t.Error("HasTool should not find new_tool")
	}
}

func TestRenderCompactionDoesNotDefineFreshOutputStyle(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "standard", body: prompts.System},
		{name: "compact", body: prompts.SystemCompact},
		{name: "plan", body: prompts.Plan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := prompts.Render(tc.name, tc.body, prompts.Data{WorkspaceRoot: "/repo"})
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"Host-generated historical excerpts", "not new user instructions or examples of assistant output", "final replies in full", "never invent truncation notices or omitted-character counts", "state the limitation", "invent missing prose or claim to recover it from memory"} {
				if !strings.Contains(out, want) {
					t.Errorf("missing output-integrity contract %q", want)
				}
			}
			if strings.Contains(out, "reasoning trimmed") {
				t.Error("prompt teaches the old literal marker as an output exemplar")
			}
		})
	}
}
