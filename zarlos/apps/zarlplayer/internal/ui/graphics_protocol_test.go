package ui_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strconv"
	"strings"
	"testing"
)

// Model the deletion selectors from Kitty's graphics protocol, not the writer's
// bookkeeping: d=a/A acts on ALL visible placements even when i is supplied;
// d=i/I targets i, optionally restricted to p. Uppercase additionally frees data.
// https://sw.kovidgoyal.net/kitty/graphics-protocol/#deleting-images
// This intentionally does not decode pixels or emulate terminal reflow.
type graphicsState struct {
	pixels           map[uint32]bool
	placements       map[uint32]map[uint32]bool
	pendingID        uint32
	pendingPlacement uint32
	pendingPlaces    bool
}

func newGraphicsState() *graphicsState {
	return &graphicsState{pixels: make(map[uint32]bool), placements: make(map[uint32]map[uint32]bool)}
}
func (s *graphicsState) visible(id uint32) bool { return s.pixels[id] && len(s.placements[id]) > 0 }
func (s *graphicsState) place(id, p uint32) {
	if !s.pixels[id] {
		return
	} // Placement cannot resurrect deleted pixel data.
	if s.placements[id] == nil {
		s.placements[id] = make(map[uint32]bool)
	}
	s.placements[id][p] = true
}
func (s *graphicsState) apply(t *testing.T, stream string) {
	t.Helper()
	for {
		start := strings.Index(stream, "\x1b_G")
		if start < 0 {
			return
		}
		stream = stream[start+3:]
		end := strings.Index(stream, "\x1b\\")
		if end < 0 {
			t.Fatal("unterminated graphics command")
		}
		control, _, _ := strings.Cut(stream[:end], ";")
		stream = stream[end+2:]
		params := make(map[string]string)
		for _, field := range strings.Split(control, ",") {
			key, value, ok := strings.Cut(field, "=")
			if ok {
				params[key] = value
			}
		}
		id := func(key string) uint32 { n, _ := strconv.ParseUint(params[key], 10, 32); return uint32(n) }
		switch params["a"] {
		case "T", "t":
			s.pendingID, s.pendingPlacement = id("i"), id("p")
			s.pendingPlaces = params["a"] == "T"
			if params["m"] != "1" {
				s.pixels[s.pendingID] = true
				if s.pendingPlaces {
					s.place(s.pendingID, s.pendingPlacement)
				}
				s.pendingID = 0
			}
		case "":
			if s.pendingID != 0 && params["m"] == "0" {
				s.pixels[s.pendingID] = true
				if s.pendingPlaces {
					s.place(s.pendingID, s.pendingPlacement)
				}
				s.pendingID = 0
			}
		case "p":
			s.place(id("i"), id("p"))
		case "d":
			s.pendingID = 0
			s.pendingPlaces = false
			switch params["d"] {
			case "a", "A":
				for imageID, placements := range s.placements {
					if len(placements) > 0 {
						delete(s.placements, imageID)
						if params["d"] == "A" {
							delete(s.pixels, imageID)
						}
					}
				}
			case "i", "I":
				imageID := id("i")
				if _, specific := params["p"]; specific {
					delete(s.placements[imageID], id("p"))
				} else {
					delete(s.placements, imageID)
				}
				if params["d"] == "I" && len(s.placements[imageID]) == 0 {
					delete(s.pixels, imageID)
				}
			default:
				t.Fatalf("unmodelled delete selector: %q", control)
			}
		}
	}
}

func distinctCover(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			im.SetRGBA(x, y, c)
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, im); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestPreviewReplacementPreservesVisibleNowPlayingProtocol(t *testing.T) {
	for _, diff := range []string{"selection changed", "\x1b[15;1Hselection changed\n"} {
		t.Run(fmt.Sprintf("newline=%t", strings.Contains(diff, "\n")), func(t *testing.T) {
			o, write := nativeArtOutput(t)
			main := distinctCover(t, color.RGBA{R: 210, A: 255})
			a := distinctCover(t, color.RGBA{G: 180, A: 255})
			b := distinctCover(t, color.RGBA{B: 220, A: 255})
			state := newGraphicsState()
			previewPair(o, main, a, 20, 10)
			state.apply(t, write("\x1b[?1049h"))
			previewPair(o, main, b, 20, 10)
			changed := write(diff)
			state.apply(t, changed)
			if !state.visible(kittyImageID(main)) {
				t.Fatal("selection upload deleted visible now-playing artwork")
			}
			if !state.visible(kittyPreviewID(b)) || state.visible(kittyPreviewID(a)) {
				t.Fatal("selection image placement incorrect")
			}
			if strings.Contains(changed, "a=t,f=100,q=2,i="+strconv.FormatUint(uint64(kittyImageID(main)), 10)+",") || strings.Contains(changed, "a=T") {
				t.Fatal("header was needlessly reuploaded")
			}
			previewPair(o, main, a, 20, 10)
			revisit := write("cached revisit")
			state.apply(t, revisit)
			if !state.visible(kittyImageID(main)) || !state.visible(kittyPreviewID(a)) || strings.Contains(revisit, "a=T") || strings.Contains(revisit, "a=t") {
				t.Fatal("cached revisit lost image or retransmitted pixels")
			}
			o.publishImages(kittyFrame(1, 1, 7, 5, main), kittyPlacement(1, 1, 7, 5, main), "", "", "hidden")
			state.apply(t, write("hide preview"))
			if !state.visible(kittyImageID(main)) || state.visible(kittyPreviewID(a)) || !state.pixels[kittyPreviewID(a)] {
				t.Fatal("preview hide affected header or discarded preview pixels")
			}
		})
	}
}

func TestOwnedImageDeletionNeverClearsOtherImagesProtocol(t *testing.T) {
	o, write := nativeArtOutput(t)
	main, next := []byte("now playing"), []byte("next playing")
	preview := []byte("selected cover")
	state := newGraphicsState()
	const unrelated uint32 = 42
	state.pixels[unrelated] = true
	state.place(unrelated, 7)
	previewPair(o, main, preview, 20, 10)
	state.apply(t, write("\x1b[?1049h"))
	previewPair(o, next, preview, 20, 10)
	state.apply(t, write("new track"))
	if !state.visible(kittyPreviewID(preview)) || !state.visible(unrelated) || state.pixels[kittyImageID(main)] {
		t.Fatal("main replacement affected selection/unowned image or retained old main pixels")
	}
	for i := range 10 {
		previewPair(o, next, []byte(fmt.Sprintf("selection %d", i)), 20, 10)
		state.apply(t, write("selection"))
		if !state.visible(kittyImageID(next)) || !state.visible(unrelated) {
			t.Fatal("preview eviction deleted main/unowned image")
		}
	}
	o.invalidate()
	state.apply(t, write("resize recovery"))
	if !state.visible(kittyImageID(next)) || !state.visible(unrelated) {
		t.Fatal("resize cleanup affected another image")
	}
	state.apply(t, write("\x1b[?1049l"))
	if !state.visible(unrelated) || len(state.pixels) != 1 {
		t.Fatal("exit cleanup freed unowned pixels or leaked owned pixels")
	}
}

// Exercise the wire stream command by command: a complete upload has pixels but
// no placement, and the old image stays visible until the replacement is placed.
func TestChunkedNativeReplacementRetainsVisiblePixelsUntilPlace(t *testing.T) {
	o, write := nativeArtOutput(t)
	main := []byte("main")
	old := []byte("old preview")
	newPreview := bytes.Repeat([]byte("new preview pixels"), 400)
	state := newGraphicsState()
	previewPair(o, main, old, 20, 10)
	state.apply(t, write("\x1b[?1049h"))
	previewPair(o, main, newPreview, 20, 10)
	stream := write("selection changed")
	newID := kittyPreviewID(newPreview)
	chunks, placed := 0, false
	for {
		start := strings.Index(stream, "\x1b_G")
		if start < 0 {
			break
		}
		stream = stream[start:]
		end := strings.Index(stream, "\x1b\\")
		if end < 0 {
			t.Fatal("unterminated command")
		}
		command := stream[:end+2]
		stream = stream[end+2:]
		isUpload := strings.Contains(command, "a=t,") || (chunks > 0 && strings.HasPrefix(command, "\x1b_Gm="))
		isPlace := strings.Contains(command, fmt.Sprintf("a=p,i=%d,", newID))
		state.apply(t, command)
		if isUpload {
			chunks++
			if !state.visible(kittyPreviewID(old)) || !state.visible(kittyImageID(main)) || state.visible(newID) {
				t.Fatal("upload chunk changed visible artwork before placement")
			}
		}
		if isPlace {
			placed = true
			if !state.visible(newID) || !state.visible(kittyPreviewID(old)) || !state.visible(kittyImageID(main)) {
				t.Fatal("new placement did not precede old placement detach")
			}
		}
	}
	if chunks < 2 || !placed || state.visible(kittyPreviewID(old)) || !state.visible(newID) || !state.visible(kittyImageID(main)) {
		t.Fatal("incomplete chunked preview swap")
	}
}

func TestChunkedMainReplacementRetainsVisiblePixelsUntilPlace(t *testing.T) {
	o, write := nativeArtOutput(t)
	old := []byte("old main")
	preview := []byte("selected")
	newMain := bytes.Repeat([]byte("new main pixels"), 400)
	state := newGraphicsState()
	previewPair(o, old, preview, 20, 10)
	state.apply(t, write("\x1b[?1049h"))
	previewPair(o, newMain, preview, 20, 10)
	stream := write("new track")
	newID := kittyImageID(newMain)
	chunks, placed := 0, false
	for {
		start := strings.Index(stream, "\x1b_G")
		if start < 0 {
			break
		}
		stream = stream[start:]
		end := strings.Index(stream, "\x1b\\")
		if end < 0 {
			t.Fatal("unterminated command")
		}
		command := stream[:end+2]
		stream = stream[end+2:]
		isUpload := strings.Contains(command, "a=t,") || (chunks > 0 && strings.HasPrefix(command, "\x1b_Gm="))
		isPlace := strings.Contains(command, fmt.Sprintf("a=p,i=%d,", newID))
		state.apply(t, command)
		if isUpload {
			chunks++
			if !state.visible(kittyImageID(old)) || !state.visible(kittyPreviewID(preview)) || state.visible(newID) {
				t.Fatal("main upload chunk changed visible artwork before placement")
			}
		}
		if isPlace {
			placed = true
			if !state.visible(newID) || !state.visible(kittyImageID(old)) || !state.visible(kittyPreviewID(preview)) {
				t.Fatal("main placement did not precede old image free")
			}
		}
	}
	if chunks < 2 || !placed || state.pixels[kittyImageID(old)] || !state.visible(newID) || !state.visible(kittyPreviewID(preview)) {
		t.Fatal("incomplete chunked main swap")
	}
}
