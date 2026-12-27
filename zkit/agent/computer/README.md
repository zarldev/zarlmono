# Typed computer feedback

`render.Renderer` pairs a native capture method with its request type. It does
not choose a backend, encode an image, invoke a model, or submit input. Use a
single renderer to correlate observations across sources. Observation IDs are
local to that renderer. Source sequences start at one, can have gaps and may
complete out of order. They order samples, **not changes in application state**.

## Browser

```go
r := render.New()
observe := r.Render[browser.SemanticRequest, browser.SemanticObservation]
result, err := observe(ctx, session.ObserveSemantic, browser.SemanticRequest{
    IncludeTargets: true,
})
```

`session.Apply(ctx, request)` performs the specified action and explicit
pre/postconditions without a default sleep or implicit observation. `Act`
retains its previous settle and readback behavior. `Observe` can still return a
screenshot in addition to semantic information, but the two captures aren't
atomic. The existing model-facing `computer_act` and `computer_observe` contracts
haven't changed. No new desktop permission is granted to a model.

## Controlled X11 window

The host selects an authorized, unobscured, focused application window on a
controlled X server. It owns the connection and drains any selected events.
Bind a new `screen.Window` after a disconnect or window replacement. Don't use a
root window, a shared personal desktop, or untrusted X servers. Standard 24-bit
TrueColor BGRX displays are supported. A crop is in window pixels; the result is
an immutable, zero-origin `image.Image`. Click coordinates are relative to the
returned frame, not the root display. No PNG or base64 is needed for local vision.

```go
window := screen.NewWindow(conn, windowID)
r := render.New()
frame := r.Render[screen.CaptureRequest, screen.Frame]
req := screen.CaptureRequest{Region: image.Rect(10, 8, 30, 24)}
observe := func(ctx context.Context) (render.Rendered[screen.Frame], error) {
    return frame(ctx, window.Capture, req)
}
// An example one-shot fixture policy: click a red target when it appears.
decide := func(ctx context.Context, view render.Rendered[screen.Frame]) (bool, error) {
    if view.Value.RGBAAt(4, 3).R < 200 {
        return false, nil
    }
    _, err := window.Click(ctx, view.Capture, image.Pt(4, 3), 50*time.Millisecond)
    return err == nil, err
}
stats, err := control.Run(ctx, time.Second/60, observe, decide)
```

Supply a deadline. `Run` captures immediately, keeps a single latest sample,
and invokes the policy serially. `Captured - Decisions` counts skipped or
pending observations, not dropped inputs. Readers must treat snapshots as
read-only. Old buffers are reclaimed once readers release their references.
Use separate loops for different connections or crop/representation choices.
Cancellation joins the sampler; cancellation cannot interrupt an in-flight XGB
round trip, so bound the underlying socket's lifetime as well.

`Click` and `PressKey` submit paired, window-directed X11 `SendEvent` events,
not system-wide input. Some applications ignore synthetic events. The backend
checks sample identity, age, geometry and focus **before** dispatch; X11 does
not atomically lock the UI between those checks and delivery. The receipt
acknowledges X server processing, not application success. Verify the next
observation before retrying. A newer sample alone does not invalidate a decision
within its age budget, but submitting input invalidates **all** earlier captures,
including samples pending during the decision. In continuous policies skip
samples predating the last acknowledgement before running inference. Do not
compare timestamps across unsynchronized clocks.

## Verification (from repository root)

```sh
go test -C zkit -race -count=1 ./agent/computer/... ./ai/tools/computer/...
ZKIT_CHROME_INTEGRATION=1 go test -C zkit -count=1 ./agent/computer/browser
ZKIT_XVFB_INTEGRATION=1 go test -C zkit -race -count=1 ./agent/computer/screen
ZKIT_XVFB_INTEGRATION=1 go test -C zkit ./agent/computer/screen \
    -run '^$' -bench . -benchtime=200x -benchmem -count=3
```

The native fixture requires Linux and `Xvfb` on PATH. It starts a separate
cookie-protected server without TCP and does not use the user's display. The
64×48 benchmark compares direct capture with the renderer, then samples every
millisecond with a simulated 3 ms policy and reports sample-to-ack p95, skipped
samples and stale rejections. This measures local scheduling and transport,
not full-display throughput, game performance or model latency.
