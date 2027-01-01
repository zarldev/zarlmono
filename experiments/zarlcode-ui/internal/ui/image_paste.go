package ui

import (
	"slices"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

// Clipboard reads are always explicit; normal keyboard paste remains text-only.
func (c *chats) pasteImage(u *f.UI) {
	if !c.beginImages(u) {
		return
	}
	origin := c.current
	clipboard, ok := u.Clipboard.(f.AsyncRichClipboard)
	if !ok {
		c.finishImages(u, origin, nil, errClipboardUnavailable)
		return
	}
	clipboard.ReadFormatsAsync([]string{"image/png", "image/jpeg", "image/webp", "image/gif"}, func(_ string, data []byte, err error) {
		if err != nil || len(data) == 0 {
			u.Post(func() { c.finishImages(u, origin, nil, errClipboardEmpty) })
			return
		}
		if len(data) > maxDraftBytes {
			u.Post(func() { c.finishImages(u, origin, nil, errImageSize) })
			return
		}
		input := imageInput{name: "Pasted image", data: slices.Clone(data)}
		u.Post(func() { c.prepareImages(u, origin, input) })
	})
}
