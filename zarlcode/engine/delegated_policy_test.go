package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

func TestDelegatedTestEditPolicy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct {
		name, mode, path string
		route            []string
		interactive      bool
	}{
		{"root", "off", "fixture_test.go", nil, false},
		{"parent", "off", "fixture_test.go", []string{"parent"}, false},
		{"fallback", "off", "fixture_test.go", []string{"missing"}, false},
		{"fallback with unrelated invalid profile", "off", "fixture_test.go", []string{"missing"}, false},
		{"fallback with unrelated conversion error", "off", "fixture_test.go", []string{"missing"}, false},
		{"named", "off", "fixture_test.go", []string{"named"}, false},
		{"default target", "off", "fixture_test.go", []string{"target"}, false},
		{"default agent", "advisory", "fixture_test.go", []string{"default"}, false},
		{"nested", "off", "fixture_test.go", []string{"named", "target"}, false},
		{"nested named", "advisory", "fixture_test.go", []string{"target", "named"}, false},
		{"child fallback", "off", "fixture_test.go", []string{"named", "missing"}, false},
		{"source control", "off", "fixture.go", []string{"named"}, false},
		{"interactive off", "off", "fixture_test.go", []string{"named"}, true},
		{"interactive advisory", "advisory", "fixture_test.go", []string{"target"}, true},
		{"interactive strict", "strict", "fixture_test.go", []string{"named"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := newJudgeTestSettings(t)
			root := settings.WorkspaceRoot()
			mustWrite(t, filepath.Join(root, ".zarlcode", "agents", "writer.md"), "---\nname: writer\ndescription: Fixture\nmode: implement\n---\nNamed fixture instruction.\n")
			if tc.name == "fallback with unrelated invalid profile" {
				mustWrite(t, filepath.Join(root, ".zarlcode", "agents", "invalid.md"), "---\nname: other\ndescription: Other\nmode: invalid\n---\nOther.\n")
			}
			if tc.name == "fallback with unrelated conversion error" {
				mustWrite(t, filepath.Join(root, ".zarlcode", "agents", "invalid.md"), "---\nname: other\ndescription: Other\nmax_iterations: bogus\n---\nOther.\n")
			}
			values := map[string]string{
				prefs.KeySpawnDefaultImplementProvider: prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultExploreProvider:   prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultVerifyProvider:    prefs.ActiveModelTarget,
				prefs.KeyDecomposeJudge:                "off", prefs.KeySpawnFallback: "parent",
				prefs.KeyTestEditGuard: tc.mode, prefs.KeyPlanFirst: "off",
			}
			for _, hop := range tc.route {
				switch hop {
				case "target":
					values[prefs.KeySpawnDefaultImplementModel] = "target-model"
				case "default":
					values[prefs.KeySpawnDefaultImplementAgent] = "writer"
				}
			}
			for key, value := range values {
				if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, key, value); err != nil {
					t.Fatal(err)
				}
			}
			var mu sync.Mutex
			var result string
			var fallback bool
			var trace []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Tools []struct {
						Function struct {
							Name string `json:"name"`
						} `json:"function"`
					} `json:"tools"`
					Messages []struct {
						Role    string          `json:"role"`
						Content json.RawMessage `json:"content"`
						Call    string          `json:"tool_call_id"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				depth := 0
				named := false
				lastCall := ""
				var receipt struct {
					TaskID      string `json:"task_id"`
					AgentLoaded bool   `json:"agent_loaded"`
				}
				for _, m := range body.Messages {
					s := string(m.Content)
					switch m.Role {
					case "system", "developer":
						named = named || strings.Contains(s, "Named fixture instruction.")
					case "user":
						for i := range tc.route {
							if strings.Contains(s, fmt.Sprintf("hop-%d", i+1)) {
								depth = i + 1
							}
						}
					case "tool":
						mu.Lock()
						trace = append(trace, fmt.Sprintf("%d %s %.350s", depth, m.Call, s))
						if m.Call == "fixture-write" {
							result = s
						}
						fallback = fallback || strings.Contains(s, "missing-profile")
						mu.Unlock()
						if m.Call == "spawn-fixture" {
							var payload string
							if json.Unmarshal(m.Content, &payload) != nil || json.Unmarshal([]byte(payload), &receipt) != nil || receipt.TaskID == "" {
								t.Errorf("invalid spawn receipt: %s", s)
							}
						}
						lastCall = m.Call
					}
				}
				if lastCall == "spawn-fixture" {
					if hop := tc.route[depth]; (hop == "named" && !receipt.AgentLoaded) || (hop == "missing" && receipt.AgentLoaded) {
						t.Errorf("wrong agent receipt at hop %d: %+v", depth, receipt)
					}
					// Ancestors can have several running descendants. Join the direct
					// child by its actual receipt, not the single-task shorthand.
					toolCompletionFixture(w, "", "agent_await", "join-fixture", fmt.Sprintf(`{"task_id":%q}`, receipt.TaskID))
					return
				}
				if lastCall != "" {
					completionFixture(w, "Done.", "")
					return
				}
				if depth > 0 {
					hop := tc.route[depth-1]
					parentTools := false
					for _, tool := range body.Tools {
						parentTools = parentTools || tool.Function.Name == "set_mode"
					}
					if hop == "missing" && named != (depth == 2) {
						t.Errorf("fallback did not reuse parent at depth %d", depth)
					}
					if (hop == "target" && (parentTools || named)) || ((hop == "named" || hop == "default") && !named) {
						t.Errorf("wrong runner for %s: parent tools=%v named=%v", hop, parentTools, named)
					}
				}
				if depth < len(tc.route) {
					agent := ""
					switch tc.route[depth] {
					case "named":
						agent = "writer"
					case "missing":
						agent = "missing-profile"
					}
					completionFixture(w, "", fmt.Sprintf(`{"agent":%q,"mode":"implement","prompt":"hop-%d"}`, agent, depth+1))
					return
				}
				offered := false
				for _, tool := range body.Tools {
					offered = offered || tool.Function.Name == "write"
				}
				if !offered {
					t.Error("write not offered")
				}
				toolCompletionFixture(w, "", "write", "fixture-write", fmt.Sprintf(`{"path":%q,"content":"package fixture"}`, tc.path))
			}))
			t.Cleanup(server.Close)
			ws, err := code.NewWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ws.Close() })
			sink := &delegatedModelSink{}
			live := engine.NewLiveRunner(openai.NewProvider("fixture", openai.WithBaseURL(server.URL)), ws, "root-model", engine.WithSettings(settings), engine.WithLiveSink(sink))
			live.SetLimits(1024, 8, 8, 2)
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
				defer cancel()
				if err := live.Close(ctx); err != nil {
					t.Error(err)
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if tc.interactive {
				err = live.RunTurn(ctx, "root")
			} else {
				err = live.RunHeadless(ctx, "root", 8).Err
			}
			if err != nil {
				t.Fatal(err)
			}
			sink.checkTargets(t, tc.route)
			mu.Lock()
			defer mu.Unlock()
			if strings.Contains(tc.name, "fallback") && !fallback {
				t.Error("missing fallback notice")
			}
			if result == "" {
				t.Log(trace)
			}
			strict := tc.path == "fixture_test.go" && (!tc.interactive || tc.mode == "strict")
			assertFixtureWrite(t, filepath.Join(root, tc.path), result, strict)
		})
	}
}

func assertFixtureWrite(t *testing.T, path, result string, strict bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if strict {
		if !os.IsNotExist(err) || !strings.Contains(result, "test_edit_strict") {
			t.Errorf("strict result %.300s, file=%q err=%v", result, data, err)
		}
		return
	}
	// The provider receives formatted output, not advisory metadata.
	if err != nil || string(data) != "package fixture" || result == "" {
		t.Errorf("writable result %.300s, file=%q err=%v", result, data, err)
	}
}

type delegatedModelSink struct {
	liveRecordingSink
	starts []runner.ConversationStarted
}

func (s *delegatedModelSink) OnConversationStarted(_ context.Context, e runner.ConversationStarted) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.starts = append(s.starts, e)
}

func (s *delegatedModelSink) checkTargets(t *testing.T, route []string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, hop := range route {
		if hop != "target" {
			continue
		}
		var models []string
		for _, e := range s.starts {
			if e.Depth == i+1 {
				models = append(models, e.Model)
			}
		}
		if len(models) != 1 || models[0] != "target-model" {
			t.Errorf("depth %d models %v, expected configured target", i+1, models)
		}
	}
}
