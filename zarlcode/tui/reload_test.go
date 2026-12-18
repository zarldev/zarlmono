package tui_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
)

func TestReloadArgumentsDoNotDispatchQueuedInput(t *testing.T) {
	f := newBeforeFixture(t)
	step(t, f.ui, window(120, 30))
	const sentinel = "not a reload"
	_, id := f.live.QueueAppend(sentinel)
	var calls atomic.Int32
	f.provider.check = func(context.Context) { calls.Add(1) }
	step(t, f.ui, textKey("/reload extra"))
	_, cmd := f.ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := f.ui.ToastText(); !strings.Contains(got, "usage: /reload") {
		t.Errorf("unexpected submit: %q", got)
	}
	if cmd != nil {
		runUIBatch(t, f.ui, cmd)
	}
	if q := f.live.QueueSnapshot(); len(q) != 1 || q[0].ID != id || q[0].Message.Content != sentinel {
		t.Errorf("queued sentinel changed: %+v", q)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("Enter dispatched %d provider calls", n)
	}
}

func TestReloadDeferredIntro(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct {
		text    string
		reloads bool
	}{{"/reload", true}, {"/reload extra", false}} {
		t.Run(tc.text, func(t *testing.T) {
			f := newBeforeFixture(t)
			step(t, f.ui, window(120, 30))
			f.ui.SetStartupReady(true)
			var original, replacement atomic.Int32
			f.provider.check = func(context.Context) { original.Add(1) }
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				replacement.Add(1)
				http.Error(w, "unexpected provider request", http.StatusBadRequest)
			}))
			t.Cleanup(server.Close)

			// Force asynchronous Build routing before the intro command can run.
			const model = "intro-build-model"
			s := engine.NewSettings(f.store, nil, nil, f.ws.Root())
			if err := s.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, prefs.KeyMainBuildModel, model); err != nil {
				t.Fatal(err)
			}
			f.ui.SetSettings(s)
			base := f.live.RunTarget()
			base.Spec.BaseURL = server.URL + "/v1"
			base.Spec.APIKey = "fixture-key"
			f.live.ApplyTarget(engine.TargetUpdate{Provider: f.provider, Spec: base.Spec, Window: base.Window})
			const marker = "intro-reload-only-marker"
			if err := os.WriteFile(filepath.Join(f.ws.Root(), "AGENTS.md"), []byte(marker), 0600); err != nil {
				t.Fatal(err)
			}
			route := f.ui.StartFreshSession(tc.text)
			if route == nil || f.ui.StartupPrompt() != tc.text {
				t.Fatalf("intro not deferred: %q", f.ui.StartupPrompt())
			}
			_, work := f.ui.Update(route())
			if got := f.live.RunTarget(); got.Model != model || got.Spec.BaseURL != base.Spec.BaseURL {
				t.Fatalf("Build route not applied to test endpoint: model=%q url=%q", got.Model, got.Spec.BaseURL)
			}
			if f.ui.StartupPrompt() != "" || work == nil {
				t.Fatal("route did not consume the deferred prompt and return work")
			}
			afterRoute := f.ui.ToastText()
			runUIBatch(t, f.ui, work)
			if tc.reloads {
				if got := f.ui.ToastText(); !strings.Contains(got, "reloaded:") {
					t.Errorf("valid reload result: %q", got)
				}
			} else if !strings.Contains(afterRoute, "usage: /reload") {
				t.Errorf("invalid reload result: %q", afterRoute)
			}
			if got := strings.Contains(f.live.Inspect(t.Context()).PromptSystem, marker); got != tc.reloads {
				t.Errorf("reload marker published=%v, want %v", got, tc.reloads)
			}
			if a, b := original.Load(), replacement.Load(); a != 0 || b != 0 {
				t.Errorf("provider calls: original=%d replacement=%d", a, b)
			}
		})
	}
}

func TestReloadDiscoveryCommands(t *testing.T) {
	for _, tc := range []struct {
		name, draft, want string
		broken, busy      bool
	}{
		{name: "slash", want: "reloaded:"},
		{name: "palette", draft: "keep this draft", want: "reloaded:"},
		{name: "partial", draft: "still here", want: "diagnostics", broken: true},
		{name: "busy", want: "busy", busy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBeforeFixture(t)
			step(t, f.ui, window(120, 30))
			marker := "workspace-reload-marker"
			if err := os.WriteFile(filepath.Join(f.ws.Root(), "AGENTS.md"), []byte(marker), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.broken {
				if err := os.WriteFile(filepath.Join(f.ws.Root(), "CLAUDE.md"), []byte{0}, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.busy {
				f.live.QueueAppend("kept")
			}
			if tc.draft != "" {
				step(t, f.ui, textKey(tc.draft))
				step(t, f.ui, tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'k'})
				step(t, f.ui, tea.PasteMsg{Content: "Reload workspace discovery"})
			} else {
				step(t, f.ui, textKey("/reload"))
			}
			_, cmd := f.ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if cmd == nil {
				t.Fatal("no reload command")
			}
			step(t, f.ui, tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 's'})
			if !strings.Contains(f.ui.ToastText(), "busy") {
				t.Fatal("settings not excluded during reload")
			}
			runUIBatch(t, f.ui, cmd)
			if got := f.ui.ToastText(); !strings.Contains(got, tc.want) {
				t.Errorf("toast %q, want %q", got, tc.want)
			}
			if got := f.ui.ComposerText(); got != tc.draft {
				t.Errorf("draft %q", got)
			}
			if strings.Contains(f.live.Inspect(t.Context()).PromptSystem, marker) == tc.busy {
				t.Error("unexpected published instructions")
			}
			if q := f.live.QueueSnapshot(); tc.busy && (len(q) != 1 || q[0].Message.Content != "kept") {
				t.Error("lost queued input")
			}
		})
	}
}

func TestReloadRetiredByClear(t *testing.T) {
	for _, tc := range []struct {
		name    string
		started bool
	}{{"cancel before start", false}, {"late result", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBeforeFixture(t)
			step(t, f.ui, window(120, 30))
			step(t, f.ui, tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 'k'})
			step(t, f.ui, tea.PasteMsg{Content: "Reload workspace discovery"})
			_, cmd := f.ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if cmd == nil {
				t.Fatal("no command")
			}
			var msg tea.Msg
			if tc.started {
				msg = cmd()
				if msg == nil || cmd() != nil {
					t.Fatal("reload command was not single use")
				}
			}
			step(t, f.ui, textKey("/clear"))
			step(t, f.ui, tea.KeyPressMsg{Code: tea.KeyEnter})
			before := f.ui.ToastText()
			if tc.started {
				step(t, f.ui, msg)
			} else if cmd() != nil {
				t.Fatal("retired command still ran")
			}
			if after := f.ui.ToastText(); before != after || strings.Contains(after, "reloaded") {
				t.Fatalf("stale result: %q => %q", before, after)
			}
		})
	}
}
