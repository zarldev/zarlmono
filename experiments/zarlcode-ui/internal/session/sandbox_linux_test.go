//go:build linux

package session_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/sandbox"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestTerminalSandboxSetting(t *testing.T) {
	for _, tc := range []struct {
		name, global, workspace, override string
		confined, invalid                 bool
	}{
		{name: "linux default"},
		{name: "global on", global: "on", confined: true},
		{name: "workspace off", global: "on", workspace: "off"},
		{name: "workspace on", global: "off", workspace: "on", confined: true},
		{name: "environment off", workspace: "on", override: "0"},
		{name: "environment on", workspace: "off", override: "1", confined: true},
		{name: "invalid", workspace: "invalid", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ZARLCODE_SANDBOX", tc.override)
			if tc.override == "" {
				if err := os.Unsetenv("ZARLCODE_SANDBOX"); err != nil {
					t.Fatal(err)
				}
			}
			cfg := setup(t, nil)
			s, _, err := cfg.Prepare(t.Context(), cfg.Root)
			if err != nil {
				t.Fatal(err)
			}
			cfg.Store = s.Store
			for scope, value := range map[prefs.Scope]string{prefs.ScopeGlobal: tc.global, prefs.ScopeWorkspace: tc.workspace} {
				if value != "" {
					if err := s.Svc.SetSetting(t.Context(), scope, prefs.KeySandbox, value); err != nil {
						t.Fatal(err)
					}
				}
			}
			sb, err := cfg.TerminalSandbox(t.Context())
			if tc.invalid {
				if !strings.Contains(session.ResumeHint(err), "cannot load settings") || sb != nil {
					t.Fatalf("expected settings error, got %v", err)
				}
				return
			}
			if err != nil || (sb != nil) != tc.confined {
				t.Fatalf("sandbox enabled=%v, want %v, err=%v", sb != nil, tc.confined, err)
			}
		})
	}
}

func TestAgentShellSandbox(t *testing.T) {
	// The standard policy grants /tmp, so put the sibling outside the system
	// temp tree. Only this test's private directory is created and removed.
	base, err := os.MkdirTemp(".", ".shell-policy-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(base); err != nil {
			t.Error(err)
		}
	})
	base, err = filepath.Abs(base)
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(base, "project")
	sibling := filepath.Join(base, "sibling")
	for _, dir := range []string{project, sibling} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(sibling, "sample"), []byte("sibling-reached\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, set := os.LookupEnv("ZARLCODE_SANDBOX"); set {
		t.Setenv("ZARLCODE_SANDBOX", "")
		if err := os.Unsetenv("ZARLCODE_SANDBOX"); err != nil {
			t.Fatal(err)
		}
	}
	for _, setting := range []string{"off", "on"} {
		for _, mode := range []string{"direct", "background", "program", "read", "write"} {
			t.Run(setting+"/"+mode, func(t *testing.T) {
				if setting == "on" {
					policy := sandbox.DefaultPolicy(project)
					for _, dir := range append(policy.ReadDirs, policy.WriteDirs...) {
						if rel, err := filepath.Rel(dir, sibling); err == nil && filepath.IsLocal(rel) {
							t.Skip("fixture is in a directory already granted by the platform policy")
						}
					}
				}
				const command = `cd ../sibling && cat sample`
				fn := llm.ToolCallFunction{Name: "bash", Arguments: `{"command":"` + command + `"}`}
				switch mode {
				case "read":
					fn = llm.ToolCallFunction{Name: "read", Arguments: `{"path":"../sibling/sample"}`}
				case "write":
					fn = llm.ToolCallFunction{Name: "write", Arguments: `{"path":"../sibling/probe-` + setting + `","content":"native write"}`}
				case "background":
					fn.Arguments = `{"command":"` + command + `","background":true}`
				case "program":
					body, err := json.Marshal(map[string]string{"script": "emit(call('bash', " + fn.Arguments + "))"})
					if err != nil {
						t.Fatal(err)
					}
					fn = llm.ToolCallFunction{Name: "program", Arguments: string(body)}
				}
				var result string
				calls := 0
				cfg := setupAt(t, project, func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
					calls++
					return func(yield func(llm.CompletionChunk, error) bool) {
						if calls == 1 {
							yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "probe", Type: "function", Function: fn}}}, nil)
							return
						}
						if calls == 2 {
							result = req.Messages[len(req.Messages)-1].Content
						}
						yield(llm.CompletionChunk{Content: "done"}, nil)
					}
				})
				prepare := cfg.Prepare
				cfg.Prepare = func(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
					s, target, err := prepare(ctx, root)
					if err != nil {
						return nil, target, err
					}
					program := "off"
					if mode == "program" {
						program = "on"
					}
					err = s.Svc.ApplySettings(ctx, prefs.ScopeWorkspace,
						prefs.SettingChange{Key: prefs.KeySandbox, Value: setting},
						prefs.SettingChange{Key: prefs.KeyProgrammaticTools, Value: program},
						prefs.SettingChange{Key: prefs.KeyProgramForegroundBash, Value: program})
					return s, target, err
				}
				var th session.Thread
				t.Cleanup(th.Close)
				th.Send(t.Context(), cfg, "Check sibling access using "+fn.Name)
				settle(t, &th)
				if th.LatestCall() == 0 || th.Status() != "ready" {
					t.Fatalf("no tool result: %s", th.Status())
				}
				if mode == "write" {
					data, err := os.ReadFile(filepath.Join(sibling, "probe-"+setting))
					if setting == "off" && (err != nil || string(data) != "native write") {
						t.Fatalf("native write: %q, %v; %.200s", data, err, result)
					}
					if setting == "on" && (!os.IsNotExist(err) || th.Tool(th.LatestCall()).Failure == "") {
						t.Fatalf("expected denied native write: %v; %.200s", err, result)
					}
					return
				}
				if mode == "read" && setting == "on" {
					if strings.Contains(result, "sibling-reached") || th.Tool(th.LatestCall()).Failure == "" {
						t.Fatalf("expected denied native read: %.200s", result)
					}
					return
				}
				if mode == "background" {
					id := th.Tool(th.LatestCall()).Process
					if id == "" {
						t.Fatalf("no process: %s", result)
					}
					var tail session.ProcessTail
					deadline := time.Now().Add(3 * time.Second)
					for {
						body, _, active := tail.Read(&th, id)
						if !active {
							result = body
							break
						}
						if time.Now().After(deadline) {
							t.Fatal("process did not exit")
						}
						time.Sleep(10 * time.Millisecond)
					}
				}
				want := "sibling-reached"
				if setting == "on" {
					want = "Permission denied"
				}
				if !strings.Contains(result, want) {
					t.Fatalf("expected %q: %.300s", want, result)
				}
			})
		}
	}
}
