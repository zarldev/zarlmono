package ui_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// artPolicyFixturePNG supplies a real image so the truncated-cache case tests
// decoding rather than merely rejecting arbitrary bytes.
func artPolicyFixturePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
