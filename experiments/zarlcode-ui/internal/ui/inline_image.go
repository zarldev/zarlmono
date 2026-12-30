package ui

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"io"
	"os"
	"time"

	f "github.com/wailsapp/wails/v3/pkg/fluidui"
)

const (
	imageRows    = 12
	maxPNGBytes  = 16 << 20
	maxPNGPixels = 8 << 20
)

type imageSource struct {
	session, call int
	root, path    string
}

type imageResult struct {
	png    []byte // original bytes for explicit draft attachment, never reread on click
	bitmap *f.Bitmap
	notice string
}

// One preview is open at a time. The view retains ownership of a cancelled
// read until it drains, even when the user switches conversations rapidly.
type inlineImage struct {
	present bool
	source  imageSource
	result  imageResult
	pending chan imageResult
	cancel  context.CancelFunc
}

func (v *inlineImage) selectSource(source imageSource) {
	if source == v.source {
		return
	}
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.source = source
	v.result = imageResult{}
	if v.pending == nil {
		v.start()
	}
}

func (v *inlineImage) start() {
	source := v.source
	if source.call == 0 {
		return
	}
	result := make(chan imageResult, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	v.pending, v.cancel = result, cancel
	go func() {
		defer cancel()
		result <- loadImage(ctx, source)
	}()
}

func (v *inlineImage) close() {
	v.selectSource(imageSource{})
	if v.pending != nil {
		<-v.pending
		v.pending = nil
	}
}

func (c *chats) pollImage() bool {
	v := &c.image
	select {
	case result := <-v.pending:
		v.pending = nil
		if v.cancel == nil {
			v.start()
			return false
		}
		v.cancel = nil
		v.result = result
		c.committed = -1
		c.refresh(false)
		return true
	default:
		return false
	}
}

func loadImage(ctx context.Context, source imageSource) imageResult {
	unavailable := imageResult{notice: "Image unavailable in this workspace. Collapse and reopen to retry."}
	if ctx.Err() != nil || source.root == "" || source.path == "" {
		return unavailable
	}
	root, err := os.OpenRoot(source.root)
	if err != nil {
		return unavailable
	}
	defer root.Close()
	before, err := root.Lstat(source.path)
	if err != nil || !before.Mode().IsRegular() {
		return unavailable
	}
	large := imageResult{notice: "Image exceeds the inline preview limit (16 MiB or 8 megapixels)."}
	if before.Size() > maxPNGBytes {
		return large
	}
	file, err := root.Open(source.path)
	if err != nil {
		return unavailable
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return unavailable
	}
	data, err := io.ReadAll(io.LimitReader(file, maxPNGBytes+1))
	if err != nil || ctx.Err() != nil {
		return unavailable
	}
	if len(data) > maxPNGBytes {
		return large
	}
	// Check and decode the same bytes. The file could be replaced on disk.
	invalid := imageResult{notice: "Cannot preview this file as a PNG."}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return invalid
	}
	if config.Width > 8192 || config.Height > 8192 || config.Width*config.Height > maxPNGPixels {
		return large
	}
	pixels, err := png.Decode(bytes.NewReader(data))
	if ctx.Err() != nil {
		return unavailable
	}
	if err != nil {
		return invalid
	}
	bitmap, err := f.NewBitmap(pixels)
	if err != nil {
		return invalid
	}
	return imageResult{png: data, bitmap: bitmap, notice: fmt.Sprintf("PNG · %d × %d · %s", config.Width, config.Height, source.path)}
}

func (c *chats) addImage(id int, path string) {
	v := &c.image
	v.present = true
	v.selectSource(imageSource{session: c.current, call: id, root: c.items[c.current].binding.root, path: path})
	caption := v.result.notice
	if v.pending != nil {
		caption = "Loading image…"
	}
	c.lines = append(c.lines, line{text: caption, legacyTool: true, tint: steel})
	if v.result.bitmap == nil {
		return
	}
	c.lines = append(c.lines, line{text: "↳ Attach to draft", attachPreview: true, tint: steel, heading: true})
	for i := 1; i <= imageRows; i++ {
		c.lines = append(c.lines, line{imageRow: i})
	}
}

// A fixed-height virtual list can start painting in the middle of an image.
// Each row clips the same fitted rectangle so scrolling never rescales it.
func (c *chats) paintImage(r *f.Renderer, b f.Rect, row int) {
	bounds := b
	bounds.X += conversationTextInset
	bounds.W -= 2 * conversationTextInset
	bounds.Y -= float64(row-1) * b.H
	bounds.H = imageRows * b.H
	if err := r.DrawBitmapClipped(bounds, b, c.image.result.bitmap, f.ImageContain, 0); err != nil && row == 1 {
		paintToolLabel(r, b, "Image preview could not be drawn.")
	}
}
