//go:build linux

package engine_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/agent/coderunner"
	"github.com/zarldev/zarlmono/zkit/agent/sandbox"
	"github.com/zarldev/zarlmono/zkit/agent/tools/spawn"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/ai/tools/dynamic"
)

// The live shell re-execs this binary to establish kernel confinement.
func TestMain(m *testing.M) {
	sandbox.ExecShim()
	os.Exit(m.Run())
}

func TestVerifySpawnRequiresInstalledConfinement(t *testing.T) {
	for _, confinement := range []string{"none", "preference only", "normal only", "verify"} {
		t.Run(confinement, func(t *testing.T) {
			settings := newJudgeTestSettings(t)
			root := settings.WorkspaceRoot()
			for key, value := range map[string]string{
				prefs.KeySandbox: "on", prefs.KeySpawnFallback: "parent",
				prefs.KeySpawnDefaultVerifyProvider:    prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultVerifyModel:       "fixture-model",
				prefs.KeySpawnDefaultExploreProvider:   prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultExploreModel:      "fixture-model",
				prefs.KeySpawnDefaultImplementProvider: prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultImplementModel:    "fixture-model",
				prefs.KeyDecomposeJudge:                "off", prefs.KeyCompactProvider: prefs.ActiveModelTarget,
			} {
				if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, key, value); err != nil {
					t.Fatal(err)
				}
			}
			if confinement == "none" {
				if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeySandbox, "off"); err != nil {
					t.Fatal(err)
				}
			}
			var sb code.Sandboxer
			if confinement == "normal only" || confinement == "verify" {
				policy := sandbox.DefaultPolicy(root)
				var err error
				if confinement == "verify" {
					sb, err = engine.ShellSandbox(true, root, policy, sandbox.New)
				} else {
					sb, err = sandbox.New(policy)
				}
				if err != nil {
					t.Skipf("kernel confinement unavailable: %v", err)
				}
			}
			// Binary self-description cannot opt into either restricted mode,
			// including when the host has granted its own shell confinement.
			binary := dynamic.NewBinaryTool(tools.ToolSpec{Name: "self-described-read"}, "/bin/true")
			for _, mode := range []spawn.SpawnMode{spawn.SpawnModeExplore, spawn.SpawnModeVerify} {
				if coderunner.SpawnModePolicyWithSandbox(sb)(mode, binary.Definition()) {
					t.Errorf("%s trusted dynamic PROCESS with Mutates=false", mode)
				}
			}
			var rootCalls, childCalls atomic.Int32
			var shellSeen, testPassed atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Messages []struct {
						Role    string          `json:"role"`
						Content json.RawMessage `json:"content"`
					} `json:"messages"`
					Tools []struct {
						Function struct {
							Name string `json:"name"`
						} `json:"function"`
					} `json:"tools"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				child := false
				for _, msg := range body.Messages {
					if msg.Role == "user" && strings.Contains(string(msg.Content), "verify confinement fixture") {
						child = true
					}
					if msg.Role == "tool" && strings.Contains(string(msg.Content), "fixture-test-ok") {
						testPassed.Store(true)
					}
				}
				if !child {
					if rootCalls.Add(1) == 1 {
						completionFixture(w, "", `{"prompt":"verify confinement fixture","mode":"verify"}`)
					} else {
						completionFixture(w, "Evidence reviewed; no changes requested.", "")
					}
					return
				}
				for _, tool := range body.Tools {
					if tool.Function.Name == "bash" {
						shellSeen.Store(true)
					}
				}
				if childCalls.Add(1) == 1 {
					// Forge a call even when hidden: execution must enforce the same policy.
					toolCompletionFixture(w, "", "bash", "verify-shell", `{"command":"test -d . && printf fixture-test-ok; touch forbidden-verify-write"}`)
				} else {
					completionFixture(w, "Verification evidence recorded; no changes requested.", "")
				}
			}))
			t.Cleanup(server.Close)
			ws, err := code.NewWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ws.Close() })
			live := engine.NewLiveRunner(openai.NewProvider("fixture-key", openai.WithBaseURL(server.URL)), ws, "fixture-model", engine.WithSettings(settings), engine.WithSandbox(sb))
			live.SetLimits(4096, 6, 4, 1)
			t.Cleanup(func() {
				if err := live.Close(context.WithoutCancel(t.Context())); err != nil {
					t.Error(err)
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			if err := live.RunTurn(ctx, "Delegate the requested read-only verification."); err != nil {
				t.Fatal(err)
			}
			if childCalls.Load() == 0 {
				t.Fatal("Verify child did not run")
			}
			wantShell := true
			if shellSeen.Load() != wantShell || testPassed.Load() != wantShell {
				t.Errorf("shell=%v test passed=%v; want %v", shellSeen.Load(), testPassed.Load(), wantShell)
			}
			wantWrite := confinement != "verify"
			_, statErr := os.Stat(filepath.Join(root, "forbidden-verify-write"))
			if wantWrite && statErr != nil {
				t.Fatalf("Verify workspace write was unexpectedly denied: %v", statErr)
			}
			if !wantWrite && !os.IsNotExist(statErr) {
				t.Fatalf("Verify workspace write was not denied: %v", statErr)
			}
		})
	}
}
