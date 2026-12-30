package ui

import (
	"context"
	"strings"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

const (
	draftSize   = 14
	draftLine   = draftSize * 1.5
	draftInsets = 18 // Native textarea: 9 pixels above and below the text.
)

// Measure the same editable surface that receives input, so pasted text,
// restored drafts and width changes all reflow without a polling loop.
func sizeComposer(u *f.UI) {
	w, _ := u.Lookup("draft")
	w.MeasureWrappedText(draftSize, 400, draftLine*u.TextScale(), f.Edges{Top: 9, Bottom: 9, Left: 13, Right: 13})
	w.Flex.MinHeight = f.Px(draftInsets + 2*draftLine*u.TextScale())
	w.Flex.MaxHeight = f.Px(draftInsets + 6*draftLine*u.TextScale())
}

func (c *chats) composer(u *f.UI) f.Element {
	canSubmit := func(draft, action string) bool {
		return action == resumeQueue || strings.TrimSpace(draft) != ""
	}
	ready := f.Computed2(c.draft, c.tray.submit, canSubmit)
	hint := f.Computed(c.tray.submit, func(action string) string {
		switch action {
		case resumeQueue:
			return "Oldest first · draft kept"
		case "Queue":
			return "Enter to queue"
		default:
			return "Enter to send · Shift+Enter for newline"
		}
	})
	return f.FlexColumn(
		f.Textarea().ID("draft").AccessibleName("Message").Placeholder("Message…  / for commands").
			FontSize(draftSize).BindValue(c.draft).Fluid().NoShrink().OnChange(func(text string) {
			// A paste and a click can arrive before FluidUI flushes its bindings.
			send, _ := u.Lookup("send")
			send.Disabled = !c.canSend.Get() || !canSubmit(text, c.tray.submit.Get())
		}),
		f.FlexRow(
			iconAction("attach-image", c.commandHint("draft.image", "Attach images"), lucide.ImagePlus, func() { c.chooseImages(u) }).BindEnabled(c.photos.editable),
			iconAction("paste-image", "Paste image from clipboard", lucide.ClipboardPaste, func() { c.pasteImage(u) }).BindEnabled(c.photos.editable),
			chromeText("", muted).ID("draft-hint").FontSize(metaSize).BindText(hint).MinWidth(f.Px(0)).Grow(1).Basis(f.Px(0)),
			f.Button("Retry").ID("retry").Variant(f.Outline).WithTooltip("Retry the previous prompt · keep this draft").BindVisible(c.canRetry).OnClick(func() {
				if c.allowTurn(c.current) && c.items[c.current].thread.Retry(context.Background(), c.currentLaunch()) {
					c.refresh(true)
				}
			}),
			f.Button("Stop").ID("stop").Variant(f.Outline).WithTooltip("Stop this turn · Esc outside a draft").BindVisible(c.canStop).OnClick(c.stop),
			f.Button("Send").ID("send").WithTooltip("Enter to submit · Shift+Enter for a new line").BindText(c.tray.submit).
				BindEnabled(f.Computed2(c.canSend, ready, func(allowed, ready bool) bool { return allowed && ready })).OnClick(func() { c.send(u) }).NoShrink(),
		).ID("draft-actions").Align(f.AlignCenter).Gap(spaceXS).NoShrink(),
	).Gap(spaceSM).NoShrink()
}
