package assets_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type ioNopCloser struct{ *bytes.Reader }

func (ioNopCloser) Close() error { return nil }

func fixturePNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func artworkBytes(t *testing.T) []byte { t.Helper(); return fixturePNG(t) }

func fixtureResponse(data []byte) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: ioNopCloser{bytes.NewReader(data)}, Header: make(http.Header)}
}
