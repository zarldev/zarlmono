package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	"image/color"
	"image/png"
	"time"
)

const fixtureLayer = "fixture"

// Get serves the same typed media boundary without files, network or credentials.
func (d *Demo) Get(ctx context.Context, ref MediaRef, q MediaQuery) (MediaResult, error) {
	if err := ctx.Err(); err != nil {
		return MediaResult{}, err
	}
	var picture image.Image
	switch ref.Kind {
	case Avatar:
		digest := sha256.Sum256([]byte(ref.PersonID))
		img := image.NewRGBA(image.Rect(0, 0, 96, 96))
		for y := range 96 {
			for x := range 96 {
				base := color.RGBA{digest[0]/2 + 30, digest[1]/2 + 30, digest[2]/2 + 30, 255}
				if (x-48)*(x-48)+(y-35)*(y-35) < 16*16 || (x-48)*(x-48)+(y-92)*(y-92) < 32*32 {
					base = color.RGBA{220, 228, 234, 255}
				}
				img.SetRGBA(x, y, base)
			}
		}
		picture = img
	case Photo, Poster:
		for _, message := range d.Messages(ref.ChatID) {
			if message.ID == ref.MessageID && ((ref.Kind == Photo && message.Image) || (ref.Kind == Poster && message.Video)) {
				picture = d.picture
				break
			}
		}
	case Video:
		return MediaResult{State: MediaState{Layer: fixtureLayer, Status: "unavailable", Problem: MediaError{Code: "demo", Message: "Offline demo contains video previews only"}}}, nil
	}
	if picture == nil {
		return MediaResult{State: MediaState{Layer: fixtureLayer, Status: "unavailable", Problem: MediaError{Code: "not-found", Message: "Fixture media unavailable"}}}, nil
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		return MediaResult{}, err
	}
	b := picture.Bounds()
	return MediaResult{Asset: Asset{Kind: ref.Kind, Data: encoded.String(), Width: b.Dx(), Height: b.Dy(), Fallback: picture}, State: MediaState{Layer: fixtureLayer, Status: "ready", CheckedAt: time.Now(), NextCheck: time.Now().Add(time.Hour)}}, nil
}
