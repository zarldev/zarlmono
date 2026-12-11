package ui

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zkit/tui/termimage"
)

type artwork struct {
	url             string
	png             []byte
	width, height   int
	err             error
	fallbackRows    []string
	preparedVersion int
}

// GraphicsOutput serializes Kitty image ownership and text writes to one borrowed
// writer. Attach it before the session's first View; the caller owns the writer.
type GraphicsOutput struct{ output *imageOutput }

// NewGraphicsOutput creates a synchronized image and text renderer for w.
func NewGraphicsOutput(w io.Writer) *GraphicsOutput {
	return &GraphicsOutput{output: &imageOutput{File: w}}
}

// Publish stages a main image and placement for the next Write.
func (o *GraphicsOutput) Publish(frame, placement, text string) {
	o.output.publish(frame, placement, text)
}

// PublishImages stages main and preview images and placements for the next Write.
func (o *GraphicsOutput) PublishImages(mainFrame, mainPlacement, previewFrame, previewPlacement, text string) {
	o.output.publishImages(mainFrame, mainPlacement, previewFrame, previewPlacement, text)
}

// Invalidate marks terminal pixels lost, for example after a resize.
func (o *GraphicsOutput) Invalidate() { o.output.invalidate() }

// Write synchronizes image changes with a renderer text write.
func (o *GraphicsOutput) Write(p []byte) (int, error) { return o.output.Write(p) }

// WriteString synchronizes image changes with a renderer string write.
func (o *GraphicsOutput) WriteString(s string) (int, error) { return o.Write([]byte(s)) }

var _ io.Writer = (*GraphicsOutput)(nil)

// imageOutput retains the temporary same-package compatibility surface.
type imageOutput struct {
	File                              io.Writer
	mu                                sync.Mutex
	frame, placement, text            string
	previewFrame, previewPlacement    string
	uploadedID                        uint32
	paintedPlacement                  string
	active, placed                    bool
	invalidated                       bool
	previewID                         uint32
	previewPainted                    string
	previewPlaced, previewInvalidated bool
	previewCache                      []previewPixels // least recently used first
}

type previewPixels struct {
	id    uint32
	bytes int
}

func depthFrame(frame, placement string) string {
	if strings.Contains(placement, ",z=-1,") {
		return strings.Replace(frame, "\x1b_Ga=T,", "\x1b_Ga=T,z=-1,", 1)
	}
	return frame
}

func (o *imageOutput) publish(frame, placement, text string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.frame, o.placement, o.text = depthFrame(frame, placement), placement, text
	o.previewFrame, o.previewPlacement = "", ""
}

func (o *imageOutput) publishImages(mainFrame, mainPlacement, previewFrame, previewPlacement, text string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.frame, o.placement = depthFrame(mainFrame, mainPlacement), mainPlacement
	o.previewFrame, o.previewPlacement, o.text = previewFrame, previewPlacement, text
}

// A resize may discard terminal pixels. Defer clearing each slot until visible.
func (o *imageOutput) invalidate() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.invalidated, o.previewInvalidated = true, true
}

func deletePixels(b *strings.Builder, id uint32) {
	// d=I targets this image ID; d=A would delete every visible image.
	fmt.Fprintf(b, "\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
}
func deletePlacement(b *strings.Builder, id uint32) {
	// d=i with p removes only this placement, retaining its pixel data.
	fmt.Fprintf(b, "\x1b_Ga=d,d=i,i=%d,p=1,q=2\x1b\\", id)
}

// The cache stores only terminal ownership metadata, never historical PNG frames.
func (o *imageOutput) previewIndex(id uint32) int {
	for i, entry := range o.previewCache {
		if entry.id == id {
			return i
		}
	}
	return -1
}
func (o *imageOutput) touchPreview(id uint32, size int) {
	if i := o.previewIndex(id); i >= 0 {
		size = o.previewCache[i].bytes
		o.previewCache = append(o.previewCache[:i], o.previewCache[i+1:]...)
	}
	o.previewCache = append(o.previewCache, previewPixels{id, size})
}

// kittyRawBytes counts the original payload without retaining its base64 encoding.
func kittyRawBytes(frame string) int {
	var encoded, padding int
	for rest := frame; ; {
		start := strings.Index(rest, "\x1b_G")
		if start < 0 {
			break
		}
		rest = rest[start+3:]
		end := strings.Index(rest, "\x1b\\")
		if end < 0 {
			break
		}
		chunk := rest[:end]
		if sep := strings.IndexByte(chunk, ';'); sep >= 0 {
			payload := chunk[sep+1:]
			encoded += len(payload)
			padding += strings.Count(payload, "=")
		}
		rest = rest[end+2:]
	}
	return encoded*3/4 - padding
}

func (o *imageOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	enter := bytes.Contains(p, []byte("\x1b[?1049h"))
	exit := bytes.Contains(p, []byte("\x1b[?1049l"))
	active := o.active || enter
	uploaded, placed, painted := o.uploadedID, o.placed, o.paintedPlacement
	invalidated := o.invalidated
	previewID, previewPlaced, previewPainted := o.previewID, o.previewPlaced, o.previewPainted
	previewInvalidated := o.previewInvalidated
	cache := append([]previewPixels(nil), o.previewCache...)
	// Work on local state until the single underlying write succeeds.
	local := imageOutput{previewCache: cache}
	if enter || bytes.Contains(p, []byte("\x1bc")) {
		uploaded, placed, painted = 0, false, ""
		previewID, previewPlaced, previewPainted = 0, false, ""
		local.previewCache = nil
		invalidated, previewInvalidated = false, false
	}
	var prepare, before, after strings.Builder
	if active {
		dest := &after
		if exit {
			dest = &before
		}
		if exit {
			if uploaded != 0 {
				deletePixels(dest, uploaded)
			}
			for _, entry := range local.previewCache {
				deletePixels(dest, entry.id)
			}
			uploaded, placed, painted, invalidated = 0, false, "", false
			previewID, previewPlaced, previewPainted, previewInvalidated = 0, false, "", false
			local.previewCache = nil
		} else {
			id := kittyPlacementID(o.placement)
			if id == 0 || o.frame == "" {
				if placed {
					deletePlacement(dest, uploaded)
				}
				placed, painted = false, ""
			} else {
				old := uploaded
				if invalidated && uploaded != 0 {
					// A real resize may have destroyed this ID's pixels.
					deletePixels(dest, uploaded)
					uploaded, placed, painted = 0, false, ""
				}
				if uploaded != id {
					// Transmit first; retain the previous placement until the
					// replacement pixels have been completely delivered.
					dest.WriteString(kittyTransmission(o.frame))
					dest.WriteString(o.placement)
					if old != 0 && old != id {
						deletePixels(dest, old)
					}
					uploaded, placed, painted = id, true, o.placement
				} else if !placed || painted != o.placement || invalidatesGraphics(p) {
					dest.WriteString(o.placement)
					placed, painted = true, o.placement
				}
				invalidated = false
			}
			// Selection metadata must never precede its cover. Upload while the
			// previous pair is visible, then swap before text; reassert after
			// text clears/scrolls inside the same synchronized transaction.
			dest = &before
			pid := kittyPlacementID(o.previewPlacement)
			if pid == 0 || o.previewFrame == "" {
				if previewPlaced {
					deletePlacement(dest, previewID)
				}
				previewPlaced, previewPainted = false, ""
			} else {
				uploadDest := &prepare
				if previewInvalidated {
					// Resize recovery can reuse the same ID: delete before uploading,
					// but keep both inside sync so a surviving cover is not blanked
					// while its replacement bytes are being delivered.
					uploadDest = dest
					for _, entry := range local.previewCache {
						deletePixels(dest, entry.id)
					}
					local.previewCache = nil
					previewID, previewPlaced, previewPainted = 0, false, ""
					previewInvalidated = false
				}
				if local.previewIndex(pid) < 0 {
					var evicted []uint32
					size := kittyRawBytes(o.previewFrame)
					total := size
					for _, entry := range local.previewCache {
						total += entry.bytes
					}
					for len(local.previewCache) >= 8 || (total > 16<<20 && len(local.previewCache) > 0) {
						old := local.previewCache[0]
						local.previewCache = local.previewCache[1:]
						total -= old.bytes
						evicted = append(evicted, old.id)
					}
					// Do not remove the current cover while a cold upload is
					// in progress. Place the new image, then retire the old one.
					uploadDest.WriteString(kittyTransmission(o.previewFrame))
					dest.WriteString(o.previewPlacement)
					if previewPlaced && previewID != pid {
						deletePlacement(dest, previewID)
					}
					for _, old := range evicted {
						deletePixels(dest, old)
					}
					local.touchPreview(pid, size)
					previewID, previewPlaced, previewPainted = pid, true, o.previewPlacement
				} else {
					if !previewPlaced || previewID != pid || previewPainted != o.previewPlacement || invalidatesGraphics(p) {
						dest.WriteString(o.previewPlacement)
						if previewPlaced && previewID != pid {
							deletePlacement(dest, previewID)
						}
						previewID, previewPlaced, previewPainted = pid, true, o.previewPlacement
					}
					local.touchPreview(pid, 0)
				}
			}
		}
	}
	// The text renderer's own sync end would otherwise expose metadata before
	// our post-clear placements. Own the complete transaction, not just text.
	text, setup := p, []byte(nil)
	transaction := active && !exit
	if transaction {
		text = bytes.ReplaceAll(text, []byte(ansi.SetModeSynchronizedOutput), nil)
		text = bytes.ReplaceAll(text, []byte(ansi.ResetModeSynchronizedOutput), nil)
		// Alternate-screen entry and RIS must run before uploading/placing.
		setupEnd := 0
		for _, sequence := range []string{"\x1b[?1049h", "\x1bc"} {
			if i := bytes.LastIndex(text, []byte(sequence)); i >= 0 {
				setupEnd = max(setupEnd, i+len(sequence))
			}
		}
		setup, text = text[:setupEnd], text[setupEnd:]
		if previewPlaced && invalidatesGraphics(text) {
			after.WriteString(o.previewPlacement)
		}
	}
	payload := make([]byte, 0, len(setup)+prepare.Len()+before.Len()+len(text)+after.Len()+len(ansi.SetModeSynchronizedOutput)+len(ansi.ResetModeSynchronizedOutput))
	payload = append(payload, setup...)
	payload = append(payload, prepare.String()...)
	if transaction {
		payload = append(payload, ansi.SetModeSynchronizedOutput...)
	}
	payload = append(payload, before.String()...)
	payload = append(payload, text...)
	payload = append(payload, after.String()...)
	if transaction {
		payload = append(payload, ansi.ResetModeSynchronizedOutput...)
	}
	n, err := o.File.Write(payload)
	if err == nil && n != len(payload) {
		err = io.ErrShortWrite
	}
	if err != nil {
		o.uploadedID, o.placed, o.paintedPlacement = 0, false, ""
		o.previewID, o.previewPlaced, o.previewPainted = 0, false, ""
		o.previewCache = nil
		return 0, err
	}
	o.active, o.uploadedID, o.placed, o.paintedPlacement, o.invalidated = active && !exit, uploaded, placed, painted, invalidated
	o.previewID, o.previewPlaced, o.previewPainted, o.previewInvalidated = previewID, previewPlaced, previewPainted, previewInvalidated
	o.previewCache = local.previewCache
	return len(p), nil
}
func (o *imageOutput) WriteString(s string) (int, error) { return o.Write([]byte(s)) }

// Main and preview IDs occupy disjoint halves of the Kitty ID namespace.
func kittyImageID(data []byte) uint32 { return termimage.ID(data) }

// kittyTransmission stores pixels without placing them or moving the cursor.
// The writer places the completed image, then removes the previous placement.
func kittyTransmission(frame string) string {
	start := strings.Index(frame, "\x1b_G")
	end := strings.LastIndex(frame, "\x1b\\")
	if start < 0 || end < start {
		return ""
	}
	stream := frame[start : end+2]
	sep := strings.IndexByte(stream, ';')
	if sep < 0 {
		return ""
	}
	id, m := "", "0"
	for _, field := range strings.Split(stream[3:sep], ",") {
		if strings.HasPrefix(field, "i=") {
			id = strings.TrimPrefix(field, "i=")
		}
		if strings.HasPrefix(field, "m=") {
			m = strings.TrimPrefix(field, "m=")
		}
	}
	if id == "" {
		return ""
	}
	return "\x1b_Ga=t,f=100,q=2,i=" + id + ",m=" + m + stream[sep:]
}

func kittyPreviewID(data []byte) uint32 { return kittyImageID(data) | 0x80000000 }

func kittyPlacementID(placement string) uint32 {
	const marker = "\x1b_Ga=p,i="
	start := strings.Index(placement, marker)
	if start < 0 {
		return 0
	}
	start += len(marker)
	end := strings.IndexByte(placement[start:], ',')
	if end < 0 {
		return 0
	}
	id, err := strconv.ParseUint(placement[start:start+end], 10, 32)
	if err != nil {
		return 0
	}
	return uint32(id)
}

func kittyFrame(x, y, cols, rows int, data []byte) string {
	return kittyFrameWithID(x, y, cols, rows, data, kittyImageID(data))
}
func kittyPreviewFrame(x, y, cols, rows int, data []byte) string {
	return kittyFrameWithID(x, y, cols, rows, data, kittyPreviewID(data))
}
func kittyFrameWithID(x, y, cols, rows int, data []byte, id uint32) string {
	return termimage.Frame(x, y, cols, rows, data, id)
}

func kittyPlacement(x, y, cols, rows int, data []byte) string {
	return kittyPlacementAtZ(x, y, cols, rows, data, 0)
}
func kittyPreviewPlacement(x, y, cols, rows int, data []byte) string {
	return kittyPlacementWithID(x, y, cols, rows, data, kittyPreviewID(data), 0)
}
func kittyPlacementAtZ(x, y, cols, rows int, data []byte, z int) string {
	return kittyPlacementWithID(x, y, cols, rows, data, kittyImageID(data), z)
}
func kittyPlacementWithID(x, y, cols, rows int, data []byte, id uint32, z int) string {
	if len(data) == 0 {
		return ""
	}
	return termimage.Placement(x, y, cols, rows, id, z)
}

// GraphicsImageID returns the content-derived main-image ID.
func GraphicsImageID(data []byte) uint32 { return kittyImageID(data) }

// GraphicsPreviewID returns the content-derived preview ID in its disjoint namespace.
func GraphicsPreviewID(data []byte) uint32 { return kittyPreviewID(data) }

// GraphicsFrame builds a main-image Kitty frame.
func GraphicsFrame(x, y, cols, rows int, data []byte) string {
	return kittyFrame(x, y, cols, rows, data)
}

// GraphicsPreviewFrame builds a preview-image Kitty frame.
func GraphicsPreviewFrame(x, y, cols, rows int, data []byte) string {
	return kittyPreviewFrame(x, y, cols, rows, data)
}

// GraphicsPlacement builds a main-image Kitty placement.
func GraphicsPlacement(x, y, cols, rows int, data []byte) string {
	return kittyPlacement(x, y, cols, rows, data)
}

// GraphicsPlacementAtZ builds a main-image Kitty placement at a depth.
func GraphicsPlacementAtZ(x, y, cols, rows int, data []byte, z int) string {
	return kittyPlacementAtZ(x, y, cols, rows, data, z)
}

// GraphicsPreviewPlacement builds a preview-image Kitty placement.
func GraphicsPreviewPlacement(x, y, cols, rows int, data []byte) string {
	return kittyPreviewPlacement(x, y, cols, rows, data)
}

// GraphicsTransmission extracts a pixel-only Kitty transmission from a frame.
func GraphicsTransmission(frame string) string { return kittyTransmission(frame) }

func invalidatesGraphics(data []byte) bool {
	var state byte
	for len(data) > 0 {
		sequence, _, n, next := ansi.DecodeSequence(data, state, nil)
		if n <= 0 {
			return false
		}
		data, state = data[n:], next
		if bytes.ContainsAny(sequence, "\n\v\f") {
			return true
		}
		if bytes.HasPrefix(sequence, []byte("\x1b[")) {
			switch sequence[len(sequence)-1] {
			case 'J', 'L', 'M', 'S', 'T':
				return true
			}
		}
	}
	return false
}
