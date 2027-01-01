package ui_test

import (
	"context"
	"strings"
	"testing"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type testClipboard struct{ text string }

func (c *testClipboard) ReadText() (string, error) { return c.text, nil }
func (c *testClipboard) WriteText(s string) error  { c.text = s; return nil }

func TestSelectAndCopy(t *testing.T) {
	launch := sessionLaunch(t, sessionModel{inputs: make(chan []llm.Message, 3)})
	launch.Store = nil
	s := openScreen(t, launch)
	u := s.v.UI
	clip := new(testClipboard)
	u.Clipboard = clip
	s.click("draft")
	u.TextInput("héllo 🐾")
	s.frames(2)
	s.click("send")
	s.wait()
	b, _ := u.Bounds("conversation")
	u.PointerDown(b.X+16, b.Y+34)
	u.PointerMove(b.X+190, b.Y+34)
	u.PointerUp(b.X+190, b.Y+34)
	s.frames(2)
	if !u.Visible("copy-selection") {
		t.Fatalf("missing selection, focus %q", u.Focused())
	}
	if err := u.KeyDownWithModifiers(f.KeyC, f.Modifiers{Control: true}); err != nil {
		t.Fatal(err)
	}
	u.KeyUp(f.KeyC, false)
	if clip.text != "héllo 🐾" {
		t.Fatalf("prompt copied as %q (focus %q)", clip.text, u.Focused())
	}
	copyButton, _ := u.Lookup("copy-selection")
	if copyButton.Icons.Leading != lucide.Check || s.text("state") != "ready" {
		t.Fatal("copy should confirm on the button without replacing session status")
	}
	s.wait()
	if copyButton.Icons.Leading != lucide.Copy {
		t.Fatal("copy confirmation did not settle")
	}
	s.click("inspect-plan")
	b, _ = u.Bounds("inspect-body")
	u.PointerDown(b.X+7+7.8*7, b.Y+10)
	u.PointerMove(b.X+7, b.Y+10)
	u.PointerUp(b.X+7, b.Y+10)
	s.frames(3)
	s.capture("desktop-highlight")
	s.click("copy-selection")
	if clip.text != "no plan" {
		t.Fatalf("reverse inspector selection copied %q", clip.text)
	}
}

type previewReply string

func (previewReply) Name() string { return "fixture" }
func (p previewReply) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) { yield(llm.CompletionChunk{Content: string(p)}, nil) }
}

func TestLocalPreview(t *testing.T) {
	const address = "http://127.0.0.1:8765/dashboard"
	launch := sessionLaunch(t, previewReply("[Pulse]("+address+")"))
	launch.Store = nil
	s := openScreen(t, launch)
	u := s.v.UI
	s.click("draft")
	u.TextInput("show Pulse")
	s.frames(2)
	s.click("send")
	s.wait()
	if len(u.SystemWebViews()) != 0 || s.text("inspect-preview") == "Preview" {
		t.Fatal("local link should be offered but not opened")
	}
	s.click("inspect-preview")
	views := u.SystemWebViews()
	if len(views) != 1 || views[0].Props.URL != address || !views[0].Props.JavaScript || len(views[0].Props.AllowedOrigins) != 0 || len(views[0].VisibleRegions) == 0 {
		t.Fatalf("preview: %v, %q", views, s.text("preview-state"))
	}
	s.click("preview-reload")
	if next := u.SystemWebViews(); len(next) != 1 || next[0].Instance == views[0].Instance {
		t.Fatal("reload did not replace preview")
	}
	s.click("inspect-plan")
	if len(u.SystemWebViews()[0].VisibleRegions) != 0 {
		t.Fatal("browser still visible over plan")
	}
	s.click("new")
	if len(u.SystemWebViews()) != 0 {
		t.Fatal("browser leaked to another session")
	}
	s.click("inspector-tools")
	s.click("inspect-preview")
	for _, bad := range []string{"https://example.org:8765/", "http://localhost:9000@another.host/", "file:///etc/passwd", "http://127.0.0.1:99999/"} {
		s.click("preview-url")
		u.KeyDownWithModifiers(f.KeyA, f.Modifiers{Control: true})
		u.KeyUp(f.KeyA, false)
		u.TextInput(bad)
		s.frames(2)
		s.click("preview-go")
		if len(u.SystemWebViews()) != 0 || !strings.Contains(s.text("preview-state"), "loopback") {
			t.Fatalf("invalid address accepted: %s", bad)
		}
	}
}

func TestPreviewWaitsForPage(t *testing.T) {
	const page = "http://127.0.0.1:8765/"
	launch := sessionLaunch(t, previewReply("[Pulse]("+page+")"))
	launch.Store = nil
	s := openScreen(t, launch)
	s.click("inspector-tools")
	s.click("inspect-preview")
	s.click("draft")
	s.v.UI.TextInput("start Pulse")
	s.frames(2)
	s.click("send")
	s.wait()
	if views := s.v.UI.SystemWebViews(); len(views) != 1 || views[0].Props.URL != page || s.v.UI.Focused() != "draft" {
		t.Fatalf("waiting preview: %v focus=%q", views, s.v.UI.Focused())
	}
}

func TestPreviewFollowsChat(t *testing.T) {
	for _, mode := range []string{"live", "paused"} {
		t.Run(mode, func(t *testing.T) {
			provider := &writeRequest{release: make(chan struct{})}
			launch := sessionLaunch(t, provider)
			launch.Store = nil
			s := openScreen(t, launch)
			u := s.v.UI
			s.click("inspector-tools")
			s.click("inspect-preview")
			s.click("preview-url")
			u.TextInput("http://localhost:8765/dashboard")
			s.frames(2)
			s.click("preview-go")
			before := u.SystemWebViews()[0]
			if mode == "paused" {
				s.click("preview-toggle")
			}
			s.click("draft")
			u.TextInput("write example.txt")
			s.frames(2)
			s.click("send")
			deadline := time.Now().Add(5 * time.Second)
			for s.text("inspect-changes") != "Changes 1" && time.Now().Before(deadline) {
				s.frames(1)
			}
			if s.text("inspect-changes") != "Changes 1" {
				t.Fatal("fixture edit not recorded", s.text("state"))
			}
			if mode == "paused" {
				// Let the pending reload expire while the reply is held open.
				until := time.Now().Add(500 * time.Millisecond)
				for time.Now().Before(until) {
					s.frames(1)
					time.Sleep(10 * time.Millisecond)
				}
				if u.SystemWebViews()[0].Instance != before.Instance {
					t.Fatal("reloaded while paused")
				}
				s.click("preview-toggle")
			}
			for u.SystemWebViews()[0].Instance == before.Instance && time.Now().Before(deadline) {
				s.frames(1)
				time.Sleep(10 * time.Millisecond)
			}
			after := u.SystemWebViews()[0]
			if after.Instance == before.Instance || after.Props.URL != before.Props.URL || s.text("state") == "ready" {
				t.Fatal("preview did not refresh before reply finished", s.text("preview-state"))
			}
			if mode == "live" && u.Focused() != "draft" {
				t.Fatal("refresh stole composer focus", u.Focused())
			}
			close(provider.release)
			s.wait()
			if u.SystemWebViews()[0].Instance != after.Instance {
				t.Fatal("reply alone reloaded preview")
			}
		})
	}
}
