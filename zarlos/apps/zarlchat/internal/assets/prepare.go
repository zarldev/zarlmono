// Package assets owns validated media preparation, local caching and shared work.
// Rendering consumes typed chat assets and never chooses a provider or opens SQL.
package assets

import (
	"bytes"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

const (
	maxPictureBytes = 32 << 20
	maxNativeBytes  = 4 << 20
	codeSize        = "size"
	codeUnavailable = "unavailable"
	codeCache       = "cache"
)

type pixels struct{ source image.Image }

func (p pixels) ColorModel() color.Model { return p.source.ColorModel() }
func (p pixels) Bounds() image.Rectangle { return p.source.Bounds() }
func (p pixels) At(x, y int) color.Color { return p.source.At(x, y) }
func scaled(src image.Image, edge int) image.Image {
	b := src.Bounds()
	scale := min(1.0, float64(edge)/float64(b.Dx()), float64(edge)/float64(b.Dy()))
	w, h := max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	return dst
}

// Prepare validates provider bytes once and preserves native-resolution pixels.
// A separate small PNG is the cache's portable fallback, not its native image.
func Prepare(raw chat.RawMedia) (chat.Asset, string, error) {
	if raw.Kind == chat.Video {
		if len(raw.Data) == 0 || len(raw.Data) > 64<<20 {
			return chat.Asset{}, "", chat.MediaError{Code: codeSize, Message: "Video exceeds the 64 MiB playback limit"}
		}
		return chat.Asset{Kind: raw.Kind, Data: string(raw.Data)}, "", nil
	}
	limit := maxPictureBytes
	maxPixels := int64(24_000_000)
	edge := 2048
	if raw.Kind == chat.Avatar {
		limit = 2 << 20
		maxPixels = 1_000_000
		edge = 256
	}
	if raw.Kind == chat.Poster {
		limit = 256 << 10
		maxPixels = 1_000_000
		edge = 1024
	}
	if len(raw.Data) == 0 {
		return chat.Asset{}, "", chat.MediaError{Code: codeUnavailable, Message: "Picture is unavailable"}
	}
	if len(raw.Data) > limit {
		return chat.Asset{}, "", chat.MediaError{Code: codeSize, Message: "Picture exceeds its download byte limit"}
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw.Data))
	if err != nil {
		return chat.Asset{}, "", chat.MediaError{Code: "format", Message: "Unsupported or corrupt picture format"}
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return chat.Asset{}, "", chat.MediaError{Code: "pixels", Message: "Picture exceeds the safe decoded pixel limit"}
	}
	src, _, err := image.Decode(bytes.NewReader(raw.Data))
	if err != nil {
		return chat.Asset{}, "", chat.MediaError{Code: "format", Message: "Picture decoding failed"}
	}
	var native image.Image
	var encoded bytes.Buffer
	for _, size := range []int{edge, min(edge, 1536), min(edge, 1024)} {
		native = scaled(src, size)
		encoded.Reset()
		if err := png.Encode(&encoded, native); err != nil {
			return chat.Asset{}, "", err
		}
		if encoded.Len() <= maxNativeBytes {
			break
		}
	}
	if encoded.Len() > maxNativeBytes {
		return chat.Asset{}, "", chat.MediaError{Code: codeSize, Message: "Prepared picture exceeds the local asset limit"}
	}
	fallback := scaled(native, 256)
	var small bytes.Buffer
	if err := png.Encode(&small, fallback); err != nil {
		return chat.Asset{}, "", err
	}
	b := native.Bounds()
	return chat.Asset{Kind: raw.Kind, Data: encoded.String(), Width: b.Dx(), Height: b.Dy(), Fallback: pixels{fallback}}, small.String(), nil
}
func prepared(kind chat.MediaKind, data, small string, width, height int) (chat.Asset, error) {
	if kind == chat.Video {
		if len(data) == 0 || len(data) > 64<<20 {
			return chat.Asset{}, chat.MediaError{Code: codeCache, Message: "Invalid cached video"}
		}
		return chat.Asset{Kind: kind, Data: data}, nil
	}
	if len(data) == 0 || len(data) > maxNativeBytes || len(small) == 0 || len(small) > 300<<10 {
		return chat.Asset{}, chat.MediaError{Code: codeCache, Message: "Invalid cached picture"}
	}
	cfg, format, err := image.DecodeConfig(bytes.NewBufferString(data))
	if err != nil || format != "png" || cfg.Width != width || cfg.Height != height || width < 1 || height < 1 || width > 2048 || height > 2048 {
		return chat.Asset{}, chat.MediaError{Code: codeCache, Message: "Invalid cached picture metadata"}
	}
	fallbackCfg, _, err := image.DecodeConfig(bytes.NewBufferString(small))
	if err != nil || fallbackCfg.Width < 1 || fallbackCfg.Height < 1 || fallbackCfg.Width > 256 || fallbackCfg.Height > 256 {
		return chat.Asset{}, chat.MediaError{Code: codeCache, Message: "Invalid cached fallback"}
	}
	fallback, _, err := image.Decode(bytes.NewBufferString(small))
	if err != nil {
		return chat.Asset{}, err
	}
	return chat.Asset{Kind: kind, Data: data, Width: width, Height: height, Fallback: pixels{fallback}}, nil
}
