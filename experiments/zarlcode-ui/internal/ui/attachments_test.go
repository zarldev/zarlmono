package ui_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

func attachmentPNG(t *testing.T) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 2, 3))
	im.Set(0, 0, color.RGBA{G: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func dropImages(t *testing.T, s *screen, files fstest.MapFS) {
	t.Helper()
	b, _ := s.v.UI.Bounds("draft")
	if !s.v.UI.DropFiles(b.X+10, b.Y+10, files) {
		t.Fatal("composer refused file drop")
	}
	s.frames(1)
	waitForFrame(t, s, func() bool {
		return s.v.UI.Visible("draft-images") && s.text("image-notice") != "Preparing images locally…"
	})
}

func TestDroppedImagesReachProvider(t *testing.T) {
	inputs := make(chan []llm.Message, 2)
	launch := sessionLaunch(t, sessionModel{inputs: inputs})
	prepare := launch.Prepare
	launch.Prepare = func(ctx context.Context, root string) (*engine.Settings, engine.TargetUpdate, error) {
		settings, target, err := prepare(ctx, root)
		target.Spec = engine.ProviderSpec{Name: "openai", Model: "gpt-4o"}
		return settings, target, err
	}
	s := openScreen(t, launch)
	s.click("skip")
	data := attachmentPNG(t)
	dropImages(t, s, fstest.MapFS{"A.png": {Data: data}, "B.png": {Data: data}})
	if !strings.Contains(s.text("image-name"), "A.png") || len(inputs) != 0 {
		t.Fatal("expected a local preview", s.accessible())
	}
	s.click("image-next")
	if !strings.Contains(s.text("image-name"), "B.png") {
		t.Fatal("second image not selected")
	}
	s.click("image-remove")
	s.click("close-session")
	s.click("close-cancel")
	s.click("new")
	if s.v.UI.Visible("draft-images") {
		t.Fatal("image leaked to another conversation")
	}
	s.click("close-session")
	if !strings.Contains(s.text("image-name"), "A.png") {
		t.Fatal("lost draft on close", s.accessible())
	}
	s.click("draft")
	s.v.UI.TextInput("look at this image")
	s.frames(2)
	s.click("send")
	s.wait()
	if len(inputs) != 1 {
		t.Fatal("expected one request", s.accessible())
	}
	for _, m := range <-inputs {
		if m.Role != llm.RoleUser {
			continue
		}
		if m.Content != "look at this image" || len(m.Parts) != 2 || m.Parts[1].Image == nil || m.Parts[1].Image.DataURI != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(data) {
			t.Fatal("expected original PNG in provider message")
		}
		if s.v.UI.Visible("draft-images") || !strings.Contains(s.accessible(), "1 image attached") {
			t.Fatal("wrong settled attachment state", s.accessible())
		}
		return
	}
	t.Fatal("no user prompt")
}

type imageClipboard struct {
	testClipboard
	data []byte
}

func (*imageClipboard) ReadFormats([]string) (string, []byte, error) {
	panic("unexpected blocking clipboard read")
}
func (*imageClipboard) WriteFormats(map[string][]byte) error { panic("unexpected clipboard write") }
func (c *imageClipboard) ReadFormatsAsync(_ []string, done func(string, []byte, error)) {
	done("image/png", c.data, nil)
}

func TestPasteAndRejectImage(t *testing.T) {
	s := openScreen(t, sessionLaunch(t, runFixture{}))
	s.click("skip")
	s.v.UI.Clipboard = &imageClipboard{data: attachmentPNG(t)}
	s.click("paste-image")
	s.wait()
	if !strings.Contains(s.text("image-name"), "Pasted image") {
		t.Fatal(s.accessible())
	}
	dropImages(t, s, fstest.MapFS{"bad.png": {Data: []byte("not PNG")}})
	if !strings.Contains(s.text("image-notice"), "valid PNG") || !strings.Contains(s.text("image-name"), "Pasted image") {
		t.Fatal("bad drop altered draft", s.accessible())
	}
	s.click("image-remove")
	s.click("image-remove")
	if s.v.UI.Visible("draft-images") {
		t.Fatal("image not removed")
	}
}

func TestImageDraftNeverQueuedAsText(t *testing.T) {
	p := interactiveStreams{requests: make(chan liveRequest, 1)}
	s := openScreen(t, sessionLaunch(t, p))
	s.click("skip")
	r := p.start(t, s, "busy")
	dropImages(t, s, fstest.MapFS{"wait.png": {Data: attachmentPNG(t)}})
	s.click("draft")
	s.v.UI.TextInput("wait for this")
	pressCommandKey(t, s, f.KeyEnter, f.Modifiers{Control: true})
	if s.v.UI.Visible("queue-count") || s.text("draft") != "wait for this" || !s.v.UI.Visible("draft-images") {
		t.Fatal("lost multipart draft", s.accessible())
	}
	r.output <- "done"
	close(r.output)
	s.wait()
	if len(p.requests) != 0 || !s.v.UI.Visible("draft-images") {
		t.Fatal("image was sent without confirmation")
	}
}
