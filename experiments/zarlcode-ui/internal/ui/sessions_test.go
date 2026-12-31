package ui_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/ui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm/openaicodex"
	"github.com/zarldev/zarlmono/zkit/db"
)

// Exercise the actual Codex adapter with synthetic SSE, no account or credentials.
func TestSessionWindow(t *testing.T) {
	requests := make(chan string, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model, Instructions string
			Input               json.RawMessage
			Stream              bool
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if r.URL.Path != "/codex/responses" || req.Model != "gpt-6-luna" || req.Instructions == "" || !req.Stream {
			t.Errorf("wrong Codex route: %s, %s, stream=%v", r.URL.Path, req.Model, req.Stream)
		}
		requests <- string(req.Input)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"luna answer\"}\n\n")
		w.(http.Flusher).Flush()
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":3,\"output_tokens\":2,\"total_tokens\":5}}}\n\n")
	}))
	t.Cleanup(server.Close)
	provider := openaicodex.NewProvider(openaicodex.StaticTokenSource{T: openaicodex.Token{Access: "test-only", AccountID: "fixture", Expires: time.Now().Add(time.Hour)}}, openaicodex.WithModel(session.Luna), openaicodex.WithBaseURL(server.URL), openaicodex.WithNoRetry())
	root := t.TempDir()
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	settings := engine.NewSettings(store, nil, nil, root)
	for _, key := range []string{prefs.KeyDecomposeJudge, prefs.KeyEnableWeb, prefs.KeyEnableMCP, prefs.KeyEnableComputer, prefs.KeySpawnEnabled} {
		if err := settings.Svc.SetSetting(t.Context(), prefs.ScopeWorkspace, key, "off"); err != nil {
			t.Fatal(err)
		}
	}
	launch := session.Launch{Root: root, Prepare: func(context.Context, string) (*engine.Settings, engine.TargetUpdate, error) {
		return engine.NewSettings(store, nil, nil, root), engine.TargetUpdate{Provider: provider, Spec: engine.ProviderSpec{Name: "openai-codex", Model: session.Luna}, Window: 128000}, nil
	}}
	v, err := ui.NewSessions(launch, session.Luna, "")
	if err != nil {
		t.Fatal(err)
	}
	u := v.UI
	r, err := f.NewRenderer(1280, 830, 1, v.Theme)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	t.Cleanup(u.Close)
	t.Cleanup(v.Close)
	u.MeasureWidget = r.MeasureWidget
	if err := v.Layout(1280, 830); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	frame := func() {
		t.Helper()
		v.Update()
		u.Flush()
		u.Update(time.Since(start))
		if err := u.Layout(f.Rect{W: 1280, H: 830}); err != nil {
			t.Fatal(err)
		}
	}
	frame()
	frame()
	click := func(id string) {
		t.Helper()
		b, ok := u.Bounds(id)
		if !ok || b.W < 10 || b.H < 10 {
			t.Fatal("missing", id, b)
		}
		u.PointerDown(b.X+8, b.Y+8)
		u.PointerUp(b.X+8, b.Y+8)
		frame()
		frame()
	}
	text := func(id string) string {
		for _, w := range u.Inspect() {
			if w.ID == id {
				return w.Text
			}
		}
		t.Fatal("missing", id)
		return ""
	}
	send := func(prompt string, keyboard bool) string {
		t.Helper()
		click("draft")
		u.TextInput(prompt)
		frame()
		if keyboard {
			if err := u.KeyDownWithModifiers(f.KeyEnter, f.Modifiers{Control: true}); err != nil {
				t.Fatal(err)
			}
			u.KeyUp(f.KeyEnter, false)
		} else {
			click("send")
		}
		frame()
		frame()
		deadline := time.Now().Add(4 * time.Second)
		for v.NextUpdate() >= 0 && time.Now().Before(deadline) {
			frame()
		}
		frame()
		frame()
		if text("state") != "ready" || text("draft") != "" {
			t.Fatalf("state=%s draft=%q", text("state"), text("draft"))
		}
		select {
		case input := <-requests:
			if !strings.Contains(input, prompt) {
				t.Fatal(input)
			}
			return input
		default:
			t.Fatal("no Codex request")
			return ""
		}
	}
	send("first question", false)
	if input := send("second question", true); !strings.Contains(input, "luna answer") || !strings.Contains(input, "first question") {
		t.Fatal(input)
	}
	click("draft")
	u.TextInput("private draft")
	frame()
	split, _ := u.Bounds("conversation")
	click("sidebar-toggle")
	// Advance the host clock through the drawer transition before measuring.
	start = start.Add(-250 * time.Millisecond)
	frame()
	frame()
	full, _ := u.Bounds("conversation")
	if u.Visible("sessions") || full.W <= split.W {
		t.Fatal("sidebar width not reclaimed")
	}
	if err := u.KeyDownWithModifiers(f.KeyB, f.Modifiers{Control: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyB, false)
	start = start.Add(-250 * time.Millisecond)
	frame()
	frame()
	if !u.Visible("sessions") || text("draft") != "private draft" {
		t.Fatal("sidebar toggle lost draft")
	}
	click("new")
	if text("draft") != "" {
		t.Fatal("draft leaked into new session")
	}
	if input := send("unrelated", false); strings.Contains(input, "first question") || strings.Contains(input, "luna answer") {
		t.Fatal("history crossed sessions")
	}
	click("sessions")
	if text("draft") != "private draft" || text("title") != "first question" {
		t.Fatal("session switch did not restore draft and title")
	}
	u.DrawViewport(r, f.Rect{W: 1280, H: 830})
	click("commands")
	if !u.Visible("actions") {
		t.Fatal("command palette not visible")
	}
	u.KeyDown(f.KeyEscape, false)
	frame()
	frame()
	if u.Visible("actions") {
		t.Fatal("escape did not close palette")
	}
}
