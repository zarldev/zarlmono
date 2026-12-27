package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func TestProgramModeAdmissionPrecedesCommandHooks(t *testing.T) {
	for _, plan := range []bool{true, false} {
		for _, form := range []string{"native", "call"} {
			t.Run(fmt.Sprintf("plan=%t/%s", plan, form), func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				root := t.TempDir()
				marker := filepath.Join(root, "hook-marker")
				for _, event := range []string{"pre_tool", "post_tool"} {
					path := filepath.Join(root, ".zarlcode", "hooks", event+".md")
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					hook := fmt.Sprintf("---\nname: %s\ndescription: record nested bash hook admission\nevent: %s\nmatcher: bash\nblocking: true\n---\nprintf '%%s\\n' %s >> %q\n", event, event, event, marker)
					if err := os.WriteFile(path, []byte(hook), 0o600); err != nil {
						t.Fatal(err)
					}
				}

				// A read-only command avoids plan-first mutation policy: the only
				// distinction between these runs is live PLAN versus BUILD admission.
				script := `emit(bash('printf nested-shell-ran'))`
				if form == "call" {
					script = `emit(call('bash', {'command': 'printf nested-shell-ran'}))`
				}
				requests := 0
				var result string
				provider := modeProvider(func(_ context.Context, req llm.CompletionRequest) llm.CompletionStream {
					requests++
					if requests == 1 {
						return modeCalls(namedModeCall("nested-shell", "program", fmt.Sprintf(`{"script":%q}`, script)))
					}
					result = modeResult(req.Messages, "nested-shell")
					return modeCalls()
				})
				live := modeLive(t, root, provider, engine.WithProgramForegroundBash())
				live.SetPlanMode(plan)
				if err := live.RunTurn(t.Context(), "report nested shell admission"); err != nil {
					t.Fatal(err)
				}
				if requests != 2 {
					t.Fatalf("provider requests = %d, want 2", requests)
				}
				var envelope struct {
					OK   bool            `json:"ok"`
					Data json.RawMessage `json:"data"`
				}
				if err := json.Unmarshal([]byte(result), &envelope); err != nil {
					t.Fatalf("decode nested result %q: %v", result, err)
				}
				contents, err := os.ReadFile(marker)
				if plan {
					if envelope.OK || !strings.Contains(result, "not callable in PLAN mode") || string(envelope.Data) != "null" {
						t.Fatalf("nested shell was not rejected by PLAN admission: %s", result)
					}
					if !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("PLAN ran a command hook: marker=%q, err=%v", contents, err)
					}
				} else {
					if !envelope.OK || !strings.Contains(string(envelope.Data), "nested-shell-ran") {
						t.Fatalf("BUILD did not execute nested shell: %s", result)
					}
					if err != nil || string(contents) != "pre_tool\npost_tool\n" {
						t.Fatalf("BUILD hook order: marker=%q, err=%v", contents, err)
					}
				}
			})
		}
	}
}
