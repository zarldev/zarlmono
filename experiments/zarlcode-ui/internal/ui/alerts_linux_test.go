//go:build linux

package ui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

type alertProvider struct{ release chan struct{} }

func (p alertProvider) Name() string { return "alerts-test" }
func (p alertProvider) Complete(ctx context.Context, _ llm.CompletionRequest) llm.CompletionStream {
	return func(yield func(llm.CompletionChunk, error) bool) {
		select {
		case <-ctx.Done():
		case <-p.release:
			yield(llm.CompletionChunk{}, &llm.RateLimitError{Permanent: true, Message: "provider-internal-message"})
		}
	}
}

func TestBackgroundAlertDeliveryUnavailable(t *testing.T) {
	if _, err := os.Stat("/usr/bin/notify-send"); err != nil {
		t.Skip("requires notify-send")
	}
	// Use a nonexistent private socket, never the user's notification daemon.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(t.TempDir(), "absent"))
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	p := alertProvider{release: make(chan struct{})}
	s := openScreen(t, sessionLaunch(t, p))
	if !strings.Contains(s.accessible(), "Desktop alerts off") {
		t.Fatal("alerts must be opt-in")
	}
	s.click("attention-alerts")
	if !strings.Contains(s.text("start-status"), "Desktop alerts on") {
		t.Fatal("no confirmation on enabling notifications")
	}
	s.click("skip")
	s.click("draft")
	s.v.UI.TextInput("Private investigation")
	s.frames(2)
	s.click("send")
	s.click("new")
	close(p.release)
	s.wait()
	if !strings.Contains(s.text("state"), "Desktop alerts unavailable") || s.text("title") == "Private investigation" {
		t.Fatalf("delivery failure was not reported in place: %q", s.text("state"))
	}
	s.click("home")
	if !strings.Contains(s.accessible(), "Desktop alerts off") {
		t.Fatal("unavailable sender kept polling")
	}
	s.click("needs-attention")
	clickNamedRow(t, s, "Private investigation")
	s.click("session-usage")
	if got := s.text("usage-notice"); !strings.Contains(got, "quota exhausted") || strings.Contains(got, "provider-internal-message") {
		t.Fatalf("expected classified quota notice, got %q", got)
	}
}
