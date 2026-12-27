// Package screen captures raw pixels from an explicitly selected X11 window on
// a controlled display. It never opens the user's display, changes focus, or
// injects global device input. The caller owns the connection and window.
package screen

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/zarldev/zarlmono/zkit/agent/computer"
	"github.com/zarldev/zarlmono/zkit/agent/computer/render"
)

var (
	// ErrRegion reports a crop outside the window, protocol limits or pixel budget.
	ErrRegion = errors.New("invalid screen capture region")
	// ErrFormat reports a display that cannot provide packed BGRX pixels.
	ErrFormat = errors.New("expected 24-bit true color in 32-bit little-endian pixels")
)

// Window binds a single non-root application window to one capture sequence.
// Use a new binding when the window is destroyed or the connection changes.
// X11 round trips are synchronous; use a dedicated, deadline-bounded transport
// for unresponsive displays. Cancellation is checked between round trips.
type Window struct {
	conn           *xgb.Conn
	id             xproto.Window
	source         render.SourceID
	visuals        map[xproto.Visualid]bool
	minKey, maxKey xproto.Keycode
	mu             sync.Mutex
	sequence       uint64
	acted          uint64
}

// NewWindow borrows conn. The caller must keep draining any selected X events.
func NewWindow(conn *xgb.Conn, id xproto.Window) *Window {
	setup := xproto.Setup(conn)
	return &Window{
		conn:    conn,
		id:      id,
		source:  render.SourceID(uuid.NewString()),
		visuals: supportedVisuals(setup),
		minKey:  setup.MinKeycode,
		maxKey:  setup.MaxKeycode,
	}
}

func supportedVisuals(setup *xproto.SetupInfo) map[xproto.Visualid]bool {
	formats := make(map[xproto.Visualid]bool)
	if setup.ImageByteOrder != xproto.ImageOrderLSBFirst || !slices.ContainsFunc(setup.PixmapFormats, func(format xproto.Format) bool {
		return format.Depth == 24 && format.BitsPerPixel == 32
	}) {
		return formats
	}
	for _, root := range setup.Roots {
		for _, depth := range root.AllowedDepths {
			if depth.Depth != 24 {
				continue
			}
			for _, v := range depth.Visuals {
				if v.Class == xproto.VisualClassTrueColor && v.RedMask == 0xff0000 && v.GreenMask == 0xff00 && v.BlueMask == 0xff {
					formats[v.VisualId] = true
				}
			}
		}
	}
	return formats
}

// CaptureRequest selects a window-relative pixel region. A zero rectangle
// requests the full window. Crops are never silently clipped or rescaled.
type CaptureRequest struct {
	Region image.Rectangle
}

// Frame is an immutable, zero-origin image. Its buffer belongs to this sample,
// including after newer frames arrive. Origin maps frame pixels to window pixels.
type Frame struct {
	pixels   []byte
	region   image.Rectangle
	geometry geometry
	stamp    stamp
}

type stamp struct {
	source   render.SourceID
	sequence uint64
	at       time.Time
}

type geometry struct {
	root   xproto.Window
	origin image.Point
	size   image.Point
}

// RenderKind identifies a raster representation regardless of the application.
func (Frame) RenderKind() computer.RenderKind { return computer.RenderKinds.FRAME }

// Origin returns the window-relative position of pixel (0,0).
func (f Frame) Origin() image.Point { return f.region.Min }

// Bounds returns the frame-local pixel extent.
func (f Frame) Bounds() image.Rectangle { return image.Rectangle{Max: f.region.Size()} }

// ColorModel reports the opaque RGB representation returned by At.
func (Frame) ColorModel() color.Model { return color.RGBAModel }

// At reads a frame-local pixel, or transparent black outside the frame.
func (f Frame) At(x, y int) color.Color { return f.RGBAAt(x, y) }

// RGBAAt reads one unboxed pixel without converting or encoding the full image.
func (f Frame) RGBAAt(x, y int) color.RGBA {
	if !image.Pt(x, y).In(f.Bounds()) {
		return color.RGBA{}
	}
	i := 4 * (y*f.region.Dx() + x)
	return color.RGBA{R: f.pixels[i+2], G: f.pixels[i+1], B: f.pixels[i], A: 255}
}

func (w *Window) geometry() (geometry, error) {
	g, err := xproto.GetGeometry(w.conn, xproto.Drawable(w.id)).Reply()
	if err != nil {
		return geometry{}, fmt.Errorf("query window geometry: %w", err)
	}
	if g.Root == w.id || g.Depth != 24 {
		return geometry{}, ErrFormat
	}
	// GetGeometry reports parent-relative positions. SendEvent also requires
	// root coordinates, which differ for reparented and bordered windows.
	pos, err := xproto.TranslateCoordinates(w.conn, w.id, g.Root, 0, 0).Reply()
	if err != nil {
		return geometry{}, fmt.Errorf("locate window on display: %w", err)
	}
	return geometry{
		root:   g.Root,
		origin: image.Pt(int(pos.DstX), int(pos.DstY)),
		size:   image.Pt(int(g.Width), int(g.Height)),
	}, nil
}

// Capture samples an unobscured window on a controlled X11 display. CapturedAt
// is the conservative local timestamp immediately before requesting pixels,
// not when the reply was decoded. X11 does not report a compositor timestamp.
func (w *Window) Capture(ctx context.Context, req CaptureRequest) (render.Capture[Frame], error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var zero render.Capture[Frame]
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	g, err := w.geometry()
	if err != nil {
		return zero, err
	}
	bounds := image.Rectangle{Max: g.size}
	region := req.Region
	if region == (image.Rectangle{}) {
		region = bounds
	}
	// Bound each raw reply to 64 MiB, including on 32-bit clients.
	if region.Empty() || !region.In(bounds) || int64(region.Dx())*int64(region.Dy()) > 16<<20 {
		return zero, ErrRegion
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	x, y := region.Min.X, region.Min.Y
	width, height := region.Dx(), region.Dy()
	if x < 0 || x > math.MaxInt16 || y < 0 || y > math.MaxInt16 || width <= 0 || width > math.MaxUint16 || height <= 0 || height > math.MaxUint16 {
		return zero, ErrRegion
	}
	at := time.Now()
	pixels, err := xproto.GetImage(w.conn, xproto.ImageFormatZPixmap, xproto.Drawable(w.id),
		int16(x), int16(y), uint16(width), uint16(height), math.MaxUint32).Reply()
	if err != nil {
		return zero, fmt.Errorf("capture window pixels: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if !w.visuals[pixels.Visual] || pixels.Depth != 24 || len(pixels.Data) != 4*region.Dx()*region.Dy() {
		return zero, ErrFormat
	}
	w.sequence++
	return render.Capture[Frame]{
		Source: w.source, Sequence: w.sequence, CapturedAt: at,
		Value: Frame{pixels: pixels.Data, region: region, geometry: g, stamp: stamp{source: w.source, sequence: w.sequence, at: at}},
	}, nil
}
