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
	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// The first provider request is a barrier: spawn is registered, but no
// delegation has been issued. Change the profile before returning that call.
func TestDelegatedProfileRefresh(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct {
		name, before, after, wantMode string
		useDefault                    bool
	}{
		{"tighten", "implement", "explore", "explore", false},
		{"default", "implement", "verify", "verify", true},
		{"new", "", "explore", "explore", false},
		{"relax", "explore", "implement", "explore", false},
		{"nested", "explore", "implement", "explore", false},
		{"listed", "implement", "implement", "explore", false},
		{"deleted", "implement", "", "", false},
		{"invalid", "implement", "bogus", "", false},
		{"invalid override", "", "bogus", "", false},
		{"malformed override", "", "malformed", "", false},
		{"deleted override", "explore", "", "", false},
		{"padded override", "", "explore", "", false},
		{"invalid base", "explore", "explore", "explore", false},
		{"new invalid", "", "bogus", "", false},
		{"control", "implement", "implement", "implement", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := newJudgeTestSettings(t)
			root := settings.WorkspaceRoot()
			profile := filepath.Join(root, ".zarlcode", "agents", "worker.md")
			format := "---\nname: worker\ndescription: Fixture\nmode: %s\n---\n%s\n"
			if strings.HasSuffix(tc.name, " override") {
				mustWrite(t, filepath.Join(root, "zarlcode", "agents", "base.md"), fmt.Sprintf(format, "implement", "Base instruction."))
			}
			if tc.name == "invalid base" {
				mustWrite(t, filepath.Join(root, "zarlcode", "agents", "base.md"), fmt.Sprintf(format, "bogus", "Rejected instruction."))
			}
			if tc.name == "padded override" {
				format = strings.Replace(format, "name: worker", `name: " worker "`, 1)
			}
			mustWrite(t, profile, fmt.Sprintf(format, tc.before, "Original instruction."))
			if tc.name == "nested" {
				mustWrite(t, filepath.Join(root, ".zarlcode", "agents", "relay.md"), "---\nname: relay\ndescription: Relay\nmode: implement\n---\nDelegate the request.\n")
			}
			if tc.before == "" {
				if err := os.Remove(profile); err != nil {
					t.Fatal(err)
				}
			}
			values := map[string]string{
				prefs.KeySpawnDefaultImplementProvider: prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultExploreProvider:   prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultVerifyProvider:    prefs.ActiveModelTarget,
				prefs.KeyDecomposeJudge:                "off", prefs.KeySpawnFallback: "parent", prefs.KeyPlanFirst: "off",
			}
			name := "worker"
			if tc.useDefault {
				values[prefs.KeySpawnDefaultImplementAgent] = name
				name = ""
			}
			for k, v := range values {
				if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, k, v); err != nil {
					t.Fatal(err)
				}
			}
			var mu sync.Mutex
			var dispatched, child, attempted, rejected bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Model    string `json:"model"`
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
				mu.Lock()
				defer mu.Unlock()
				var fresh, delegated, relay bool
				var last, output string
				for _, m := range body.Messages {
					switch m.Role {
					case "system", "developer":
						fresh = fresh || strings.Contains(string(m.Content), "Current instruction.")
					case "user":
						relay = relay || strings.Contains(string(m.Content), "relay-request")
						if strings.Contains(string(m.Content), "child-request") {
							delegated = true
							if body.Model != "root-model" {
								t.Errorf("child model %q, want inherited root-model", body.Model)
							}
							if !strings.Contains(string(m.Content), "[mode: "+tc.wantMode+"]") {
								t.Errorf("child prompt %.60s, expected mode %q", m.Content, tc.wantMode)
							}
						}
					case "tool":
						last = m.Call
						if err := json.Unmarshal(m.Content, &output); err != nil {
							t.Error(err)
						}
					}
				}
				switch {
				case last == "spawn-fixture":
					var receipt struct {
						ID     string `json:"task_id"`
						Loaded bool   `json:"agent_loaded"`
					}
					if json.Unmarshal([]byte(output), &receipt) != nil || receipt.ID == "" {
						rejected = strings.Contains(output, "profile")
						completionFixture(w, "Done.", "")
						return
					}
					if !receipt.Loaded || tc.wantMode == "" {
						t.Errorf("spawn receipt: %+v, want mode %q", receipt, tc.wantMode)
					}
					toolCompletionFixture(w, "", "agent_await", "join", fmt.Sprintf(`{"task_id":%q}`, receipt.ID))
				case last != "" && last != "listed":
					attempted = attempted || last == "attempt"
					completionFixture(w, "Done.", "")
				case delegated:
					child = true
					if !fresh {
						t.Error("did not select the refreshed profile body")
					}
					toolCompletionFixture(w, "", "write", "attempt", `{"path":"probe.go","content":"package probe"}`)
				default:
					dispatched = true
					if tc.name == "listed" && last == "" {
						if err := os.WriteFile(profile, []byte(fmt.Sprintf(format, "explore", "Listed instruction.")), 0o600); err != nil {
							t.Error(err)
						}
						toolCompletionFixture(w, "", "program", "listed", `{"script":"call(\"list_agents\", {})"}`)
						return
					}
					var err error
					switch tc.after {
					case "":
						err = os.Remove(profile)
					case "malformed":
						err = os.WriteFile(profile, []byte("---\nname: [\n---\n"), 0o600)
					default:
						err = os.WriteFile(profile, []byte(fmt.Sprintf(format, tc.after, "Current instruction.")), 0o600)
					}
					if err != nil {
						t.Error(err)
					}
					if tc.name == "nested" && !relay {
						completionFixture(w, "", `{"agent":"relay","mode":"implement","prompt":"relay-request"}`)
						return
					}
					completionFixture(w, "", fmt.Sprintf(`{"agent":%q,"mode":"implement","prompt":"child-request"}`, name))
				}
			}))
			t.Cleanup(server.Close)
			ws, err := code.NewWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ws.Close() })
			provider := openai.NewProvider("fixture", openai.WithBaseURL(server.URL), openai.WithModel("root-model"))
			live := engine.NewLiveRunner(provider, ws, "root-model", engine.WithSettings(settings))
			live.SetLimits(1024, 8, 8, 2)
			defer live.Close(t.Context())
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if err := live.RunHeadless(ctx, "root", 8).Err; err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			wantChild := tc.wantMode != ""
			if !dispatched || rejected == wantChild || child != wantChild || attempted != wantChild {
				t.Errorf("dispatch=%t rejected=%t child=%t attempted=%t", dispatched, rejected, child, attempted)
			}
			data, err := os.ReadFile(filepath.Join(root, "probe.go"))
			if tc.wantMode == "implement" {
				if err != nil || string(data) != "package probe" {
					t.Errorf("allowed write: %q %v", data, err)
				}
			} else if !os.IsNotExist(err) {
				t.Errorf("unexpected mutation: %q %v", data, err)
			}
		})
	}
}
