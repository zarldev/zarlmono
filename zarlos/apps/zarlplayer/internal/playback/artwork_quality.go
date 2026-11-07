package playback

import (
	"encoding/hex"

	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"
)

// bestCoverURL uses only the actual provider file ID; unknown-size covers are
// retained as a fallback, while declared dimensions must fit the art loader.
func bestCoverURL(images []*metadata.Image) string {
	var best string
	bestArea, bestEnum := int64(0), -1
	for _, image := range images {
		if image == nil || len(image.GetFileId()) == 0 {
			continue
		}
		w, h := image.GetWidth(), image.GetHeight()
		if w < 0 || h < 0 || (w == 0) != (h == 0) || w > 2048 || h > 2048 {
			continue
		}
		area := int64(w) * int64(h)
		if area > 4_000_000 {
			continue
		}
		rank := 0
		if area == 0 {
			switch image.GetSize() {
			case metadata.Image_SMALL:
				rank = 1
			case metadata.Image_DEFAULT:
				rank = 2
			case metadata.Image_LARGE:
				rank = 3
			case metadata.Image_XLARGE:
				rank = 4
			}
		}
		if best == "" || area > bestArea || (area == 0 && bestArea == 0 && rank > bestEnum) {
			best = "https://i.scdn.co/image/" + hex.EncodeToString(image.GetFileId())
			bestArea, bestEnum = area, rank
		}
	}
	return best
}
