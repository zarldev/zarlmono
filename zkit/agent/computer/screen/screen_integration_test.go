package screen_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"

	"github.com/zarldev/zarlmono/zkit/agent/computer"
	"github.com/zarldev/zarlmono/zkit/agent/computer/render"
	"github.com/zarldev/zarlmono/zkit/agent/computer/screen"
)

const (
	width  = 64
	height = 48
	blue   = 0x112233
	red    = 0xcc2244
	green  = 0x22bb55
)

func fixtureWindow(t testing.TB) (*xgb.Conn, xproto.Window) {
	t.Helper()
	if os.Getenv("ZKIT_XVFB_INTEGRATION") != "1" {
		t.Skip("set ZKIT_XVFB_INTEGRATION=1 to run the private Xvfb test")
	}
	// t.Context is canceled before cleanup. Keep the server alive until the
	// client has drained, with a hard timeout for stalled protocol requests.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 20*time.Second)
	t.Cleanup(cancel)
	// One wildcard Xauthority record in a private directory. Pass the cookie
	// directly to the test client; never consult the user's Xauthority file.
	cookie := make([]byte, 16)
	rand.Read(cookie)
	auth := []byte{0xff, 0xff}
	for _, field := range [][]byte{nil, nil, []byte("MIT-MAGIC-COOKIE-1"), cookie} {
		auth = binary.BigEndian.AppendUint16(auth, uint16(len(field)))
		auth = append(auth, field...)
	}
	path := filepath.Join(t.TempDir(), "Xauthority")
	if err := os.WriteFile(path, auth, 0o600); err != nil {
		t.Fatal(err)
	}
	display := startXvfb(t, ctx, path)
	socket, err := new(net.Dialer).DialContext(ctx, "unix", display)
	if err != nil {
		t.Fatal(err)
	}
	deadline, _ := ctx.Deadline()
	if err := socket.SetDeadline(deadline); err != nil {
		socket.Close()
		t.Fatal(err)
	}
	conn, err := xgb.NewConnNetWithCookieHex(socket, hex.EncodeToString(cookie))
	if err != nil {
		socket.Close()
		t.Fatalf("connect to private Xvfb %s: %v", display, err)
	}
	t.Cleanup(func() {
		conn.Close()
		for {
			event, eventErr := conn.WaitForEvent()
			if event == nil && eventErr == nil {
				return
			}
		}
	})

	root := xproto.Setup(conn).DefaultScreen(conn).Root
	id, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatalf("allocate window: %v", err)
	}
	if err := xproto.CreateWindowChecked(conn, 24, id, root, 12, 16, width, height, 0,
		xproto.WindowClassInputOutput, 0,
		xproto.CwBackPixel|xproto.CwEventMask,
		[]uint32{blue, xproto.EventMaskButtonPress | xproto.EventMaskButtonRelease | xproto.EventMaskKeyPress | xproto.EventMaskKeyRelease}).Check(); err != nil {
		t.Fatalf("create fixture window: %v", err)
	}
	if err := xproto.MapWindowChecked(conn, id).Check(); err != nil {
		t.Fatalf("map fixture window: %v", err)
	}
	if err := xproto.SetInputFocusChecked(conn, xproto.InputFocusPointerRoot, id, xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatalf("focus fixture window: %v", err)
	}
	return conn, id
}

func TestNativeWindowOnPrivateXvfb(t *testing.T) {
	conn, id := fixtureWindow(t)
	root := xproto.Setup(conn).DefaultScreen(conn).Root
	ctx := t.Context()
	gc, err := xproto.NewGcontextId(conn)
	if err != nil {
		t.Fatalf("allocate drawing context: %v", err)
	}
	if err := xproto.CreateGCChecked(conn, gc, xproto.Drawable(id), xproto.GcForeground, []uint32{red}).Check(); err != nil {
		t.Fatalf("create drawing context: %v", err)
	}
	paint := func(pixel uint32) {
		t.Helper()
		if err := xproto.ChangeGCChecked(conn, gc, xproto.GcForeground, []uint32{pixel}).Check(); err != nil {
			t.Fatalf("set fixture color: %v", err)
		}
		if err := xproto.PolyFillRectangleChecked(conn, xproto.Drawable(id), gc,
			[]xproto.Rectangle{{X: 10, Y: 8, Width: 20, Height: 16}}).Check(); err != nil {
			t.Fatalf("draw fixture: %v", err)
		}
	}
	paint(red)

	// Checked SendEvent requests synchronize the connection, so prior events
	// are already queued when the input receipt arrives.
	nextEvent := func() xgb.Event {
		t.Helper()
		event, eventErr := conn.PollForEvent()
		if eventErr != nil || event == nil {
			t.Fatalf("expected an input event, got %v, %v", event, eventErr)
		}
		return event
	}

	w := screen.NewWindow(conn, id)
	renderer := render.New()
	capture := renderer.Render[screen.CaptureRequest, screen.Frame]
	full, err := capture(ctx, w.Capture, screen.CaptureRequest{})
	if err != nil {
		t.Fatalf("render full window: %v", err)
	}
	if got, want := full.Capture.Value.Bounds(), image.Rect(0, 0, width, height); got != want {
		t.Fatalf("full bounds = %v, want %v", got, want)
	}
	assertPixel(t, full.Capture.Value, image.Pt(0, 0), blue)
	assertPixel(t, full.Capture.Value, image.Pt(14, 11), red)

	if full.Value.RenderKind() != computer.RenderKinds.FRAME || full.Source == "" || full.Sequence != 1 {
		t.Fatalf("invalid frame provenance: %q, %d", full.Source, full.Sequence)
	}
	if _, err := w.Capture(ctx, screen.CaptureRequest{Region: image.Rect(-1, 0, 1, 1)}); !errors.Is(err, screen.ErrRegion) {
		t.Fatalf("out-of-bounds crop: %v", err)
	}
	region, err := capture(ctx, w.Capture, screen.CaptureRequest{Region: image.Rect(10, 8, 30, 24)})
	if err != nil {
		t.Fatalf("render window region: %v", err)
	}
	if got, want := region.Capture.Value.Bounds(), image.Rect(0, 0, 20, 16); got != want {
		t.Fatalf("region bounds = %v, want %v", got, want)
	}
	assertPixel(t, region.Capture.Value, image.Pt(4, 3), red)

	if _, err := w.Click(ctx, region.Capture, image.Pt(20, 0), time.Minute); !errors.Is(err, screen.ErrRegion) {
		t.Fatalf("out-of-bounds click: %v", err)
	}
	if _, err := w.Click(ctx, region.Capture, image.Pt(4, 3), 0); !errors.Is(err, screen.ErrStaleFrame) {
		t.Fatalf("expired frame: %v", err)
	}
	other := screen.NewWindow(conn, id)
	if _, err := other.Click(ctx, region.Capture, image.Pt(4, 3), time.Minute); !errors.Is(err, screen.ErrStaleFrame) {
		t.Fatalf("foreign capture: %v", err)
	}
	pending, err := capture(ctx, w.Capture, screen.CaptureRequest{})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := w.Click(ctx, region.Capture, image.Pt(4, 3), time.Minute)
	if err != nil || receipt.Source != region.Source || receipt.Sequence != region.Sequence || receipt.AcknowledgedAt.Before(receipt.SubmittedAt) || receipt.SubmittedAt.Before(region.CapturedAt) {
		t.Fatalf("click captured region: %+v, %v", receipt, err)
	}
	if _, err := w.Click(ctx, region.Capture, image.Pt(4, 3), time.Minute); !errors.Is(err, screen.ErrStaleFrame) {
		t.Fatalf("replayed click: %v", err)
	}
	if _, err := w.Click(ctx, pending.Capture, image.Pt(4, 3), time.Minute); !errors.Is(err, screen.ErrStaleFrame) {
		t.Fatalf("sample acquired before previous input: %v", err)
	}
	press, ok := nextEvent().(xproto.ButtonPressEvent)
	if !ok {
		t.Fatalf("first button event = %T, want ButtonPress", press)
	}
	assertButton(t, press, id, 14, 11)
	paint(green) // the fixture changes in response to input, not a timed delay
	release, ok := nextEvent().(xproto.ButtonReleaseEvent)
	if !ok {
		t.Fatalf("second button event = %T, want ButtonRelease", release)
	}
	assertButton(t, xproto.ButtonPressEvent(release), id, 14, 11)

	updated, err := capture(ctx, w.Capture, screen.CaptureRequest{})
	if err != nil {
		t.Fatalf("recapture after input: %v", err)
	}
	assertPixel(t, updated.Capture.Value, image.Pt(14, 11), green)
	assertPixel(t, full.Capture.Value, image.Pt(14, 11), red)
	assertPixel(t, region.Capture.Value, image.Pt(4, 3), red)
	const key = 38
	if _, err := w.PressKey(ctx, updated.Capture, key, time.Second); err != nil {
		t.Fatalf("press key: %v", err)
	}
	if down, ok := nextEvent().(xproto.KeyPressEvent); !ok || down.Detail != key || down.Event != id {
		t.Fatalf("unexpected key press: %v", down)
	}
	if up, ok := nextEvent().(xproto.KeyReleaseEvent); !ok || up.Detail != key || up.Event != id {
		t.Fatalf("unexpected key release: %v", up)
	}
	updated, err = capture(ctx, w.Capture, screen.CaptureRequest{})
	if err != nil {
		t.Fatal(err)
	}

	if err := xproto.SetInputFocusChecked(conn, xproto.InputFocusPointerRoot, root, xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatalf("remove focus: %v", err)
	}
	if _, err := w.Click(ctx, updated.Capture, image.Pt(14, 11), time.Minute); !errors.Is(err, screen.ErrFocusChanged) {
		t.Fatalf("click after focus loss error = %v, want ErrFocusChanged", err)
	}
	if err := xproto.SetInputFocusChecked(conn, xproto.InputFocusPointerRoot, id, xproto.TimeCurrentTime).Check(); err != nil {
		t.Fatalf("restore focus: %v", err)
	}
	if err := xproto.ConfigureWindowChecked(conn, id, xproto.ConfigWindowWidth, []uint32{width + 1}).Check(); err != nil {
		t.Fatalf("resize fixture: %v", err)
	}
	if _, err := w.Click(ctx, updated.Capture, image.Pt(14, 11), time.Minute); !errors.Is(err, screen.ErrGeometryChanged) {
		t.Fatalf("click after resize error = %v, want ErrGeometryChanged", err)
	}
}

func startXvfb(t testing.TB, ctx context.Context, auth string) string {
	t.Helper()
	binary, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Fatalf("find Xvfb: %v", err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create displayfd pipe: %v", err)
	}
	defer reader.Close()
	cmd := exec.CommandContext(ctx, binary, "-screen", "0", "320x240x24", "-displayfd", "3", "-nolisten", "tcp", "-auth", auth)
	cmd.ExtraFiles = []*os.File{writer}
	cmd.WaitDelay = time.Second
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	if err := cmd.Start(); err != nil {
		writer.Close()
		t.Fatalf("start Xvfb: %v", err)
	}
	writer.Close()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		t.Fatalf("read Xvfb displayfd: %v", err)
	}
	number, err := strconv.ParseUint(strings.TrimSpace(line), 10, 16)
	if err != nil {
		t.Fatalf("invalid Xvfb display number: %v", err)
	}
	return fmt.Sprintf("/tmp/.X11-unix/X%d", number)
}

func assertPixel(t *testing.T, frame image.Image, point image.Point, pixel uint32) {
	t.Helper()
	r, g, b, _ := frame.At(point.X, point.Y).RGBA()
	got := (r>>8)<<16 | (g>>8)<<8 | (b >> 8)
	if got != pixel {
		t.Fatalf("pixel at %v = %#06x, want %#06x", point, got, pixel)
	}
}

func assertButton(t *testing.T, ev xproto.ButtonPressEvent, window xproto.Window, x, y int16) {
	t.Helper()
	if ev.RootX != x+12 || ev.RootY != y+16 {
		t.Fatalf("root coordinates = (%d, %d), want (%d, %d)", ev.RootX, ev.RootY, x+12, y+16)
	}
	if ev.Event != window || ev.Detail != 1 || ev.EventX != x || ev.EventY != y {
		t.Fatalf("button event = {window:%d button:%d x:%d y:%d}, want {window:%d button:1 x:%d y:%d}",
			ev.Event, ev.Detail, ev.EventX, ev.EventY, window, x, y)
	}
}
