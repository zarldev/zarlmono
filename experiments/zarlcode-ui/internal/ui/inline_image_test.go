package ui_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

// Exercise the published generation tool without contacting an image provider.
type imageFixture struct {
	data      []byte
	turn      int
	generated int
}

func (*imageFixture) Name() string { return "openai-codex" }
func (p *imageFixture) Complete(context.Context, llm.CompletionRequest) llm.CompletionStream {
	p.turn++
	return func(yield func(llm.CompletionChunk, error) bool) {
		if p.turn == 1 {
			yield(llm.CompletionChunk{ToolCalls: []llm.ToolCall{{ID: "generate", Type: "function", Function: llm.ToolCallFunction{Name: "image_generate", Arguments: `{"prompt":"solid green"}`}}}}, nil)
			return
		}
		yield(llm.CompletionChunk{Content: "Finished."}, nil)
	}
}
func (p *imageFixture) GenerateImage(context.Context, llm.ImageGenerationRequest) (llm.GeneratedImage, error) {
	p.generated++
	return llm.GeneratedImage{MIMEType: "image/png", Data: p.data}, nil
}

func TestInlineGeneratedImage(t *testing.T) {
	var data bytes.Buffer
	im := image.NewRGBA(image.Rect(0, 0, 96, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 96; x++ {
			im.SetRGBA(x, y, color.RGBA{G: 255, A: 255})
		}
	}
	if err := png.Encode(&data, im); err != nil {
		t.Fatal(err)
	}
	provider := &imageFixture{data: data.Bytes()}
	launch := sessionLaunch(t, provider)
	// Multipart replay is provider-specific. Use the supported Codex route
	// with our offline provider, rather than the text-only fixture identity.
	prepare := launch.Prepare
	launch.Prepare = func(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		settings, target, err := prepare(ctx, root)
		target.Spec.Name = provider.Name()
		return settings, target, err
	}
	s := openScreen(t, launch)
	s.click("start-prompt")
	s.v.UI.TextInput("Make a sample")
	s.frames(2)
	s.click("start-new")
	s.wait()
	files, err := filepath.Glob(filepath.Join(launch.Root, "generated-image-*.png"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one generated file; got %q %v, UI: %s", files, err, s.accessible())
	}
	const closed = "▸ ▧ Generated image"
	const opened = "▾ ▧ Generated image"
	const caption = "PNG · 96 × 48"
	assertClosed := func(s *screen) {
		t.Helper()
		if got := s.accessible(); !strings.Contains(got, closed) || strings.Contains(got, caption) {
			t.Fatalf("image was not collapsed: %s", got)
		}
	}
	assertPreview := func(s *screen) {
		t.Helper()
		assertClosed(s)
		clickNamedRow(t, s, closed)
		s.wait()
		if got := s.accessible(); !strings.Contains(got, opened) || !strings.Contains(got, caption+" · "+filepath.Base(files[0])) {
			t.Fatalf("missing generated preview: %s", got)
		}
		u := s.v.UI
		u.DrawViewport(s.r, f.Rect{W: 1280, H: 830})
		b, _ := u.Bounds("conversation")
		pixels := s.r.Image()
		green := 0
		for y := int(b.Y); y < int(b.Y+b.H); y++ {
			p := pixels.RGBAAt(int(b.X+b.W/2), y)
			if p.G > 235 && p.R < 15 && p.B < 15 {
				green++
			}
		}
		if green < 100 {
			t.Fatalf("only %d green pixels rendered in the conversation column", green)
		}
		clickNamedRow(t, s, "Attach to draft")
		s.wait()
		if !u.Visible("draft-images") || !strings.Contains(s.text("image-name"), filepath.Base(files[0])) {
			t.Fatal("generated image not attached locally", s.accessible())
		}
		s.click("image-remove")
		clickNamedRow(t, s, opened)
		s.wait()
		assertClosed(s)
	}
	assertPreview(s)
	// Request a decode and switch sessions before the event loop can
	// receive it. The new conversation must never paint the old bitmap.
	u := s.v.UI
	press := func(id string) {
		t.Helper()
		bounds, ok := u.Bounds(id)
		if !ok || bounds.H == 0 {
			t.Fatalf("missing %s", id)
		}
		u.PointerDown(bounds.X+8, bounds.Y+8)
		u.PointerUp(bounds.X+8, bounds.Y+8)
	}
	for _, node := range u.AccessibilityTree() {
		if strings.Contains(node.Name, closed) {
			b := node.VisibleBounds
			u.PointerDown(b.X+18, b.Y+b.H/2)
			u.PointerUp(b.X+18, b.Y+b.H/2)
			break
		}
	}
	if s.v.NextUpdate() < 0 {
		t.Fatal("image request not started")
	}
	press("new")
	s.wait()
	if got := s.accessible(); strings.Contains(got, caption) || strings.Contains(got, opened) || strings.Contains(got, "Loading image") {
		t.Fatalf("stale image in new session: %s", got)
	}
	clickNamedRow(t, s, "Make a sample")
	s.wait()
	if !strings.Contains(s.accessible(), caption) {
		t.Fatal("did not restore the active preview", s.accessible())
	}
	clickNamedRow(t, s, opened)
	resumed := openScreen(t, launch)
	resumed.click("recent")
	resumed.wait()
	assertPreview(resumed)
	if provider.generated != 1 {
		t.Fatalf("preview repeated generation %d times", provider.generated)
	}
	// The source can be moved or replaced while the history is still open.
	moved := filepath.Join(launch.Root, "moved.png")
	if err := os.Rename(files[0], moved); err != nil {
		t.Fatal(err)
	}
	clickNamedRow(t, resumed, closed)
	resumed.wait()
	if got := resumed.accessible(); !strings.Contains(got, "Image unavailable") {
		t.Fatal("missing file not explained", got)
	}
	clickNamedRow(t, resumed, opened)
	if err := os.WriteFile(files[0], []byte("not a PNG"), 0600); err != nil {
		t.Fatal(err)
	}
	clickNamedRow(t, resumed, closed)
	resumed.wait()
	if !strings.Contains(resumed.accessible(), "Cannot preview") {
		t.Fatal("invalid image accepted", resumed.accessible())
	}
	clickNamedRow(t, resumed, opened)
	if err := os.Truncate(files[0], (16<<20)+1); err != nil {
		t.Fatal(err)
	}
	clickNamedRow(t, resumed, closed)
	resumed.wait()
	if !strings.Contains(resumed.accessible(), "exceeds the inline preview limit") {
		t.Fatal("oversized image accepted", resumed.accessible())
	}
	clickNamedRow(t, resumed, opened)
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, files[0]); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	clickNamedRow(t, resumed, closed)
	resumed.wait()
	if got := resumed.accessible(); !strings.Contains(got, "Image unavailable") || strings.Contains(got, caption) {
		t.Fatal("followed a replaced image symlink", got)
	}
}
