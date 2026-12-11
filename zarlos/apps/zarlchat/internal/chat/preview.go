package chat

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
)

// Thumbnail encodes an already-decoded image into a bounded 160×160 preview.
func Thumbnail(src image.Image) string {
	b := src.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 {
		return ""
	}
	for _, limit := range []float64{160, 120} {
		scale := min(1.0, limit/float64(b.Dx()), limit/float64(b.Dy()))
		w, h := max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				dst.Set(x, y, src.At(b.Min.X+x*b.Dx()/w, b.Min.Y+y*b.Dy()/h))
			}
		}
		var buf bytes.Buffer
		if png.Encode(&buf, dst) == nil && buf.Len() <= 64<<10 {
			return buf.String()
		}
	}
	return ""
}

// PreviewBytes validates an untrusted embedded thumbnail before decoding it.
// It never downloads or follows any remote media references.
func PreviewBytes(data []byte) string {
	if len(data) == 0 || len(data) > 256<<10 {
		return ""
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 2048 || cfg.Height > 2048 || int64(cfg.Width)*int64(cfg.Height) > 1_000_000 {
		return ""
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	return Thumbnail(img)
}

// DecodeThumbnail accepts only bounded preview pixels, including fixture data.
func DecodeThumbnail(data string) (image.Image, error) {
	if len(data) == 0 || len(data) > 64<<10 {
		return nil, errors.New("preview unavailable")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewBufferString(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 160 || cfg.Height > 160 {
		return nil, errors.New("invalid preview")
	}
	img, _, err := image.Decode(bytes.NewBufferString(data))
	return img, err
}

// ClearThumbnail releases preview pixels after the provider evicts media metadata.
func (b *Book) ClearThumbnail(chatID, id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	list := b.messages[chatID]
	for i, m := range list {
		if m.ID == id {
			list[i].Thumbnail = ""
		}
	}
}
