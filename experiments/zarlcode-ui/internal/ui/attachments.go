package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

var (
	errClipboardUnavailable = errors.New("Clipboard images unavailable · drop an image or use Attach")
	errClipboardEmpty       = errors.New("No supported image on the clipboard")
	errPicker               = errors.New("Cannot open image picker · drop files into the composer instead")
)

// Draft images stay with their conversation. Only the selected thumbnail
// and its controls are projected into the shared composer.
type imageDraft struct {
	items   []draftImage
	index   int
	pending bool
	notice  string
}

func (d imageDraft) active() bool { return d.pending || len(d.items) > 0 }

func (d imageDraft) parts() []llm.ContentPart {
	parts := make([]llm.ContentPart, len(d.items))
	for i, item := range d.items {
		parts[i] = item.part
	}
	return parts
}

type imageTray struct {
	visible, ready, multiple, editable *f.Property[bool]
	label, note                        *f.Property[string]
}

func (c *chats) imageBar(u *f.UI) f.Element {
	t := &c.photos
	t.visible, t.ready, t.multiple, t.editable = f.NewProperty(false), f.NewProperty(false), f.NewProperty(false), f.NewProperty(true)
	t.label, t.note = f.NewProperty(""), f.NewProperty("")
	step := func(delta int) {
		d := &c.items[c.current].images
		if n := len(d.items); n > 0 {
			d.index = (d.index + delta + n) % n
			c.syncImages()
		}
	}
	return f.FlexRow(
		iconAction("image-prev", "Previous attachment", lucide.ChevronLeft, func() { step(-1) }).BindVisible(t.multiple),
		f.NewCustom(func(r *f.Renderer, b f.Rect) {
			d := &c.items[c.current].images
			if len(d.items) != 0 {
				if err := r.DrawBitmap(b, d.items[d.index].thumb, f.ImageContain, 4); err != nil {
					paintToolLabel(r, b, "Image")
				}
			}
		}).ID("draft-thumbnail").Size(52, 44).BindVisible(t.ready).NoShrink(),
		f.FlexColumn(
			label("", ink).ID("image-name").BindText(t.label).Truncate().MinWidth(f.Px(0)),
			label("", muted).ID("image-notice").BindText(t.note).FontSize(12).Truncate().MinWidth(f.Px(0)),
		).Grow(1).Basis(f.Px(0)).MinWidth(f.Px(0)),
		iconAction("image-next", "Next attachment", lucide.ChevronRight, func() { step(1) }).BindVisible(t.multiple),
		iconAction("image-remove", "Remove image or dismiss notice", lucide.X, func() {
			d := &c.items[c.current].images
			if d.notice == "" && len(d.items) > 0 {
				d.items = slices.Delete(d.items, d.index, d.index+1)
				d.index = max(0, min(d.index, len(d.items)-1))
			}
			d.notice = ""
			c.controls()
			u.FocusWidget("draft")
		}).BindEnabled(t.editable),
	).ID("draft-images").BindVisible(t.visible).Gap(spaceXS).Align(f.AlignCenter).Padding(spaceXS, spaceSM).Background(f.Solid(raised)).NoShrink()
}

func (c *chats) syncImages() {
	s := &c.items[c.current]
	d, t := &s.images, &c.photos
	n := len(d.items)
	t.visible.Set(d.active() || d.notice != "")
	t.editable.Set(!d.pending)
	t.ready.Set(n > 0)
	t.multiple.Set(n > 1)
	name, note := "Image attachment", d.notice
	if n > 0 {
		item := d.items[d.index]
		name = fmt.Sprintf("%d/%d · %s · %d × %d", d.index+1, n, item.name, item.width, item.height)
		if note == "" {
			note = fmt.Sprintf("Send shares %d image%s with the model", n, plural(n))
			if s.thread.Busy() || len(s.thread.Queued()) != 0 {
				note = "Images stay in draft until queued work finishes"
			}
		}
	}
	if d.pending {
		note = "Preparing images locally…"
	}
	t.label.Set(name)
	t.note.Set(note)
}

func (c *chats) canAttach() bool {
	return !c.shutdownPending() && !c.usage.open.Get() && !c.inspector.processControl.open.Get() && !c.rename.shown.Get() && !c.confirm.Get() &&
		c.inspector.showChat.Get() && !c.startPage.shown.Get() && !c.settings.shown.Get() && !c.palette.Get() &&
		!c.tray.editing.Get() && !c.modelPicker.shown.Get() && !c.workspaces.shown.Get() && !c.items[c.current].binding.removed
}

// The host snapshots the drop callback before enqueuing it. Capture the
// current slot there rather than guessing where a delayed drop belongs.
func (c *chats) bindNativeDrop(u *f.UI, main f.Element) {
	origin := c.current
	main.OnFileDrop(func(paths []string) error {
		input := imageInput{paths: slices.Clone(paths)}
		u.Post(func() {
			if c.current == origin {
				c.attachImages(u, input)
			}
		})
		return nil
	})
}

func (c *chats) dropTarget(u *f.UI, main f.Element) f.Element {
	main = main.ID("composer-area")
	c.bindNativeDrop(u, main)
	// Retained hosts can also deliver a capability-limited filesystem directly.
	main.Widget.DropTypes = []string{f.FilesDropType}
	main.Widget.OnEvent = func(e f.Event) {
		if drop, ok := e.Value.(f.DragEvent); ok && e.Type == f.Drop && drop.Files != nil {
			c.attachImages(u, imageInput{files: drop.Files})
		}
	}
	return main
}

func (c *chats) beginImages(u *f.UI) bool {
	if !c.canAttach() {
		return false
	}
	d := &c.items[c.current].images
	if d.pending {
		u.Announce("Wait for the current attachment")
		return false
	}
	if len(d.items) >= maxDraftImages {
		d.notice = errImageCount.Error()
		c.syncImages()
		return false
	}
	d.pending = true
	d.notice = ""
	c.controls()
	return true
}

func (c *chats) attachImages(u *f.UI, input imageInput) {
	if c.beginImages(u) {
		c.prepareImages(u, c.current, input)
	}
}

func (c *chats) chooseImages(u *f.UI) {
	if !c.beginImages(u) {
		return
	}
	origin := c.current
	var paths []string
	u.Enqueue(f.Action{Name: "choose-images", Run: func() error {
		var err error
		paths, err = pickImageFiles()
		if err != nil {
			return errPicker
		}
		return nil
	}, Done: func(err error) {
		if err != nil || len(paths) == 0 {
			c.finishImages(u, origin, nil, err)
			return
		}
		c.prepareImages(u, origin, imageInput{paths: paths})
	}})
}

func (c *chats) prepareImages(u *f.UI, origin int, input imageInput) {
	d := c.items[origin].images
	remaining := maxDraftBytes
	for _, item := range d.items {
		remaining -= item.size
	}
	var items []draftImage
	// The toolkit owns the worker and delivers Done on the render thread. No
	// pointer into the growable conversation slice escapes to the worker.
	u.Enqueue(f.Action{Name: "prepare-images", Run: func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var err error
		items, err = input.prepare(ctx, maxDraftImages-len(d.items), remaining)
		return err
	}, Done: func(err error) { c.finishImages(u, origin, items, err) }})
}

func (c *chats) finishImages(u *f.UI, origin int, items []draftImage, err error) {
	d := &c.items[origin].images
	d.pending = false
	if err != nil {
		d.notice = "Cannot attach image · try a different file"
		switch err {
		case errImageCount, errImageFile, errImageFormat, errImageSize, errClipboardEmpty, errClipboardUnavailable, errPicker:
			d.notice = err.Error()
		}
	} else if len(items) > 0 {
		d.index = len(d.items)
		d.items = append(d.items, items...)
	}
	if origin != c.current {
		return
	}
	c.controls()
	if d.notice != "" {
		u.Announce(d.notice)
	} else if len(items) > 0 {
		u.Announce(c.photos.label.Get())
	}
	if c.canAttach() {
		u.FocusWidget("draft")
	}
}

func (c *chats) sendImages(prompt string) bool {
	s := &c.items[c.current]
	d := &s.images
	if d.pending || s.thread.Busy() || len(s.thread.Queued()) > 0 {
		return false
	}
	if strings.TrimSpace(prompt) == "" {
		d.notice = "Add a message describing what to inspect"
		c.syncImages()
		return false
	}
	if !c.allowTurn(c.current) {
		return false
	}
	first := s.thread.Len() == 0
	if !s.thread.SendWithAttachments(context.Background(), c.currentLaunch(), prompt, d.parts()) {
		d.notice = "Image input unavailable for this turn"
		c.syncImages()
		return false
	}
	*d = imageDraft{}
	if first {
		s.titleFromPrompt(prompt)
	}
	c.refresh(true)
	return true
}
