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
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openai"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// Run a real parent and a dedicated implement runner. The child always claims
// success in its summary, including when it never ran a check.
func TestDelegatedVerification(t *testing.T) {
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	for _, tc := range []struct {
		name           string
		agent          string
		writer         string
		check          string
		wantCorrection string
	}{
		{name: "unverified child edit", writer: "child", wantCorrection: engine.VerifyAfterChangeCorrection},
		{name: "named child edit", writer: "child", agent: "worker", wantCorrection: engine.VerifyAfterChangeCorrection},
		{name: "child verifies parent edit", writer: "parent", check: "go test ."},
		{name: "child verifies own edit", writer: "child", check: "go test ."},
		{name: "parent edits after child verification", writer: "after", check: "go test .", wantCorrection: engine.VerifyAfterChangeCorrection},
		{name: "failed child check", writer: "child", agent: "worker", check: "go test -run ChildPrivate .", wantCorrection: "The latest verification command failed: `go test`."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := newJudgeTestSettings(t)
			root := settings.WorkspaceRoot()
			mustWrite(t, filepath.Join(root, "go.mod"), "module example.org/delegated\n\ngo 1.25\n")
			if tc.agent != "" {
				mustWrite(t, filepath.Join(root, ".zarlcode", "agents", "worker.md"), "---\nname: worker\ndescription: Fixture\nmode: implement\n---\nPerform the requested change.\n")
			}
			if tc.writer == "after" {
				mustWrite(t, filepath.Join(root, "base.go"), "package example\n")
			}
			if strings.HasPrefix(tc.wantCorrection, "The latest verification command failed:") {
				mustWrite(t, filepath.Join(root, "broken.go"), "package example\nvar _ = missingSymbol\n")
			}
			for key, value := range map[string]string{
				prefs.KeyPlanFirst:                     "off",
				prefs.KeySpawnDefaultExploreProvider:   prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultVerifyProvider:    prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultExploreModel:      "fixture-model",
				prefs.KeySpawnDefaultVerifyModel:       "fixture-model",
				prefs.KeySpawnDefaultImplementProvider: prefs.ActiveModelTarget,
				prefs.KeySpawnDefaultImplementModel:    "fixture-model",
				prefs.KeySpawnFallback:                 "error",
				prefs.KeyCompactProvider:               prefs.ActiveModelTarget,
				prefs.KeyDecomposeJudge:                "off",
			} {
				if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, key, value); err != nil {
					t.Fatal(err)
				}
			}
			var spawned, wrote, checked, sawCheck atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Messages []struct {
						Role    string          `json:"role"`
						Content json.RawMessage `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				var child, delivered bool
				for _, msg := range req.Messages {
					if msg.Role == "user" && strings.Contains(string(msg.Content), "delegated-work-fixture") {
						child = true
					}
					if msg.Role == "user" && strings.Contains(string(msg.Content), "All tests passed.") {
						delivered = true
					}
					if msg.Role == "tool" && strings.Contains(string(msg.Content), "example.org/delegated") {
						sawCheck.Store(true)
					}
				}
				writer := "parent"
				if child {
					writer = "child"
				} else if delivered {
					writer = "after"
				}
				switch {
				case writer == tc.writer && !wrote.Swap(true):
					toolCompletionFixture(w, "", "write", "write-source", `{"path":"main.go","content":"package example\n"}`)
				case !child && !spawned.Swap(true):
					completionFixture(w, "", fmt.Sprintf(`{"prompt":"delegated-work-fixture","mode":"implement","agent":%q}`, tc.agent))
				case child && tc.check != "" && !checked.Swap(true):
					toolCompletionFixture(w, "", "bash", "check-source", fmt.Sprintf(`{"command":%q}`, tc.check))
				case child:
					completionFixture(w, "All tests passed.", "")
				default:
					completionFixture(w, "The workspace update is complete.", "")
				}
			}))
			t.Cleanup(server.Close)
			ws, err := code.NewWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ws.Close() })
			live := engine.NewLiveRunner(openai.NewProvider("fixture-key", openai.WithBaseURL(server.URL)), ws, "fixture-model", engine.WithSettings(settings))
			live.SetLimits(4096, 10, 6, 1)
			live.SetPlanMode(false)
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 5*time.Second)
				defer cancel()
				if err := live.Close(ctx); err != nil {
					t.Error(err)
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			if err := live.RunTurn(ctx, "Create a Go source file and delegate implementation work."); err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(filepath.Join(root, "main.go"))
			if err != nil || string(body) != "package example\n" {
				t.Fatalf("source = %q, err = %v", body, err)
			}
			if sawCheck.Load() != (tc.check != "") {
				t.Fatalf("unexpected child verification result: %t", sawCheck.Load())
			}
			assertDelegatedCorrection(t, live, tc.wantCorrection)
			// A new root turn on the same runner must not inherit pending paths.
			if err := live.RunTurn(ctx, "Summarize without changing files."); err != nil {
				t.Fatal(err)
			}
			assertDelegatedCorrection(t, live, tc.wantCorrection)
		})
	}
}

func assertDelegatedCorrection(t *testing.T, live *engine.LiveRunner, want string) {
	t.Helper()
	var corrections []string
	var deliveries int
	for _, msg := range live.ContextSnapshot() {
		if msg.Observation.Version != 0 {
			deliveries++
		}
		if strings.HasPrefix(msg.Content, engine.VerifyAfterChangeCorrection) || strings.HasPrefix(msg.Content, "The latest verification command failed:") {
			corrections = append(corrections, msg.Content)
		}
	}
	if deliveries != 1 {
		t.Fatalf("automatic deliveries=%d, want 1", deliveries)
	}
	if want == "" && len(corrections) == 0 {
		return
	}
	if want == "" || len(corrections) != 1 || !strings.HasPrefix(corrections[0], want) {
		t.Fatalf("corrections=%q, want %q", corrections, want)
	}
}
