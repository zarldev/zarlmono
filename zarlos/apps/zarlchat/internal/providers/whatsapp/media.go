package whatsapp

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
)

const maxMedia = 12 << 20

// Decode checks the image header before allocating pixels. Animated images use
// their first frame. No remote content or decoder metadata is emitted as ANSI.
func Decode(data []byte) (image.Image, error) {
	if len(data) > maxMedia {
		return nil, errors.New("image exceeds 12 MiB limit")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("unsupported image format")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 12_000_000 {
		return nil, errors.New("image exceeds 12 megapixel limit")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("invalid image")
	}
	return img, nil
}
