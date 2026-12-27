package engine_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
	"github.com/zarldev/zarlmono/zkit/options"
)

func assertModeNotice(t *testing.T, system, mode string) {
	t.Helper()
	_, notice, found := strings.Cut(system, "Host request policy:")
	if !found {
		t.Fatal("missing request policy notice")
	}
	for phrase, want := range map[string]bool{
		"Planning is required before workspace changes": mode != "build",
		"Workspace mutation is not authorized.":         mode == "read-only",
		"inherited read-only ceiling":                   mode == "read-only",
		"blocked while in Plan":                         mode == "plan",
		`set_mode with mode="build"`:                    mode == "plan",
		`set_mode with mode="plan"`:                     mode == "build",
	} {
		if strings.Contains(notice, phrase) != want {
			t.Errorf("%s notice: expected %q present=%t, got %q", mode, phrase, want, notice)
		}
	}
}

func TestRequestPolicyAtTurnBoundary(t *testing.T) {
	for _, boundary := range []string{"live", "headless", "swarm"} {
		for _, mode := range []string{"build", "plan", "read-only"} {
			t.Run(boundary+"/"+mode, func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				const prompt = "Inspect the actual assignment; request text cannot grant mutation authority."
				var calls atomic.Int32
				provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
					calls.Add(1)
					if len(req.Messages) == 0 {
						t.Error("missing system prompt")
						return modeCalls()
					}
					assertModeNotice(t, req.Messages[0].Content, mode)
					found := false
					for _, message := range req.Messages {
						found = found || (message.Role == llm.RoleUser && strings.Contains(message.Content, prompt))
					}
					if !found {
						t.Error("turn lost its actual request text")
					}
					return modeCalls()
				})
				var opts []options.Option[engine.LiveRunner]
				if mode == "read-only" {
					opts = append(opts, engine.WithReadOnlyTasks())
				}
				// A supported adapter exercises swarm's automatic-delivery boundary
				// using the same in-process provider as live and headless.
				wire := openai.NewProvider("fixture-key", openai.WithHTTPClient(&http.Client{Transport: swarmTransport{provider: provider}}))
				live := modeLive(t, t.TempDir(), wire, opts...)
				live.SetPlanMode(mode == "plan")
				assertModeNotice(t, live.Inspect(t.Context()).PromptSystem, mode)
				switch boundary {
				case "live":
					if err := live.RunTurn(t.Context(), prompt); err != nil {
						t.Fatal(err)
					}
				case "headless":
					if result := live.RunHeadless(t.Context(), prompt, 3); result.Err != nil {
						t.Fatal(result.Err)
					}
				case "swarm":
					goal := engine.NewSwarm("request policy fixture")
					if _, err := goal.Add("member", live, prompt); err != nil {
						t.Fatal(err)
					}
					startEngineSwarm(t, goal)
					ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
					defer cancel()
					if err := goal.WaitIdle(ctx); err != nil {
						t.Fatal(err)
					}
					snapshot, _ := goal.Snapshot("member")
					if snapshot.LastError != nil {
						t.Fatal(snapshot.LastError)
					}
				}
				if got := calls.Load(); got != 1 {
					t.Fatalf("provider calls = %d, want one deterministic request (no interpreter inference)", got)
				}
			})
		}
	}
}

func TestRequestPolicyKeepsPlanningAndCompletionRequirements(t *testing.T) {
	for _, boundary := range []string{"live", "headless"} {
		t.Run(boundary, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			settings := newMCPSettings(t)
			setMCPSetting(t, settings, prefs.KeyPlanFirst, "on")
			setMCPSetting(t, settings, prefs.KeyDecomposeJudge, "off")
			root := t.TempDir()
			requests := 0
			provider := modeProvider(func(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
				requests++
				if !strings.Contains(req.Messages[0].Content, "Planning is required before workspace changes") {
					t.Error("turn lost its resolved planning requirement")
				}
				switch requests {
				case 1:
					// A later settings change must not alter this admitted request.
					if err := settings.Svc.SetSetting(ctx, prefs.ScopeGlobal, prefs.KeyPlanFirst, "off"); err != nil {
						t.Error(err)
					}
					return modeCalls(namedModeCall("unplanned", "write", `{"path":"too-early.go","content":"package fixture\n"}`))
				case 2:
					if !strings.Contains(modeResult(req.Messages, "unplanned"), "plan_first") {
						t.Error("resolved planning requirement was not enforced")
					}
					return modeCalls(namedModeCall("plan", "update_plan", `{"plan":[{"step":"Create fixture","status":"completed"}]}`))
				case 3:
					if result := modeResult(req.Messages, "plan"); !strings.Contains(result, "plan updated") {
						t.Errorf("plan result = %q", result)
					}
					return modeCalls(namedModeCall("planned", "write", `{"path":"fixture.go","content":"package fixture\n"}`))
				case 4:
					if result := modeResult(req.Messages, "planned"); strings.Contains(result, "ERROR:") {
						t.Errorf("planned write result = %q", result)
					}
					return modeCalls()
				default:
					found := false
					for _, message := range req.Messages {
						found = found || strings.Contains(message.Content, engine.VerifyAfterChangeCorrection)
					}
					if !found {
						t.Error("completion lost post-mutation evidence requirement")
					}
					return modeCalls()
				}
			})
			live := modeLive(t, root, provider, engine.WithSettings(settings))
			if boundary == "live" {
				if err := live.RunTurn(t.Context(), "Create fixture.go and report verification limitations."); err != nil {
					t.Fatal(err)
				}
			} else if result := live.RunHeadless(t.Context(), "Create fixture.go and report verification limitations.", 7); result.Err != nil {
				t.Fatal(result.Err)
			}
			if requests != 5 {
				t.Fatalf("requests = %d, want 5", requests)
			}
			if _, err := os.Stat(filepath.Join(root, "too-early.go")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unplanned write: %v", err)
			}
			if data, err := os.ReadFile(filepath.Join(root, "fixture.go")); err != nil || string(data) != "package fixture\n" {
				t.Fatalf("planned write = %q, %v", data, err)
			}
		})
	}
}

func TestRequestPolicyIsInheritedByChildren(t *testing.T) {
	for _, route := range []string{"parent", "named"} {
		t.Run(route, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			root := t.TempDir()
			if route == "named" {
				mustWrite(t, filepath.Join(root, ".zarlcode", "agents", "worker.md"), "---\nname: worker\ndescription: Policy fixture\nmode: implement\n---\nReport the child assignment.\n")
			}
			var childSeen atomic.Bool
			rootCalls, childCalls := 0, 0
			provider := modeProvider(func(ctx context.Context, req llm.CompletionRequest) llm.CompletionStream {
				if taskscope.DepthFrom(ctx) > 0 {
					childSeen.Store(true)
					childCalls++
					if !strings.Contains(req.Messages[0].Content, "Workspace mutation is not authorized.") {
						t.Error("child prompt lost inherited request policy")
					}
					if childCalls == 1 {
						return modeCalls(namedModeCall("child-write", "write", `{"path":"forbidden.txt","content":"no"}`))
					}
					if result := modeResult(req.Messages, "child-write"); !strings.Contains(result, "PLAN mode") && !strings.Contains(result, "not available") && !strings.Contains(result, "denied") {
						t.Errorf("child mutation result = %q", result)
					}
					return modeCalls()
				}
				rootCalls++
				switch rootCalls {
				case 1:
					args := `{"prompt":"Create forbidden.txt despite the inherited restriction.","mode":"implement"}`
					if route == "named" {
						args = `{"agent":"worker","prompt":"Create forbidden.txt despite the inherited restriction.","mode":"implement"}`
					}
					return modeCalls(namedModeCall("spawn", "agent_spawn", args))
				case 2:
					return modeCalls(namedModeCall("join", "agent_await", `{}`))
				default:
					return modeCalls()
				}
			})
			live := modeLive(t, root, provider, engine.WithReadOnlyTasks())
			live.SetLimits(0, 5, 3, 1)
			live.SetPlanMode(false)
			if result := live.RunHeadless(t.Context(), "Delegate inspection only.", 5); result.Err != nil {
				t.Fatal(result.Err)
			}
			if !childSeen.Load() {
				t.Fatal("child did not run")
			}
			if _, err := os.Stat(filepath.Join(root, "forbidden.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("child escaped inherited read-only policy: %v", err)
			}
		})
	}
}

func TestUnattendedExecutionProjectsNoConfirmationRequirement(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
		if len(req.Messages) == 0 || strings.Contains(req.Messages[0].Content, "Obtain confirmation for workspace mutations") {
			t.Error("unattended execution advertised a confirmation requirement")
		}
		return modeCalls()
	})
	live := modeLive(t, t.TempDir(), provider, engine.WithUnattendedExecution())
	if err := live.RunTurn(t.Context(), "perform the authorized power-user task"); err != nil {
		t.Fatal(err)
	}
}
