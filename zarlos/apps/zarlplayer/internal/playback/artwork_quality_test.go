package playback_test

import (
	"encoding/hex"
	"testing"

	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

func TestBestNativeCover(t *testing.T) {
	id := func(n byte) []byte { return append(make([]byte, 19), n) }
	url := func(n byte) string { return "https://i.scdn.co/image/" + hex.EncodeToString(id(n)) }
	image := func(n byte, w, h int32, size metadata.Image_Size) *metadata.Image {
		return &metadata.Image{FileId: id(n), Width: proto.Int32(w), Height: proto.Int32(h), Size: size.Enum()}
	}
	for _, tc := range []struct {
		name   string
		images []*metadata.Image
		want   string
	}{
		{"unsorted", []*metadata.Image{image(1, 64, 64, metadata.Image_SMALL), image(2, 640, 640, metadata.Image_DEFAULT), image(3, 300, 300, metadata.Image_LARGE)}, url(2)},
		{"enum fallback", []*metadata.Image{image(1, 0, 0, metadata.Image_SMALL), image(2, 0, 0, metadata.Image_LARGE), image(3, 0, 0, metadata.Image_DEFAULT)}, url(2)},
		{"actual dimensions outrank enum", []*metadata.Image{image(1, 0, 0, metadata.Image_XLARGE), image(2, 300, 300, metadata.Image_SMALL)}, url(2)},
		{"stable tie", []*metadata.Image{image(1, 640, 640, metadata.Image_SMALL), image(2, 640, 640, metadata.Image_LARGE)}, url(1)},
		{"invalid skipped", []*metadata.Image{nil, {}, image(1, -1, 640, metadata.Image_LARGE), image(2, 640, 0, metadata.Image_LARGE), image(3, 2049, 100, metadata.Image_LARGE), image(4, 2048, 2048, metadata.Image_LARGE), image(5, 300, 300, metadata.Image_SMALL)}, url(5)},
		{"all oversized unavailable", []*metadata.Image{image(1, 2048, 2048, metadata.Image_LARGE)}, ""},
		{"unknown enum stable", []*metadata.Image{image(1, 0, 0, metadata.Image_Size(99)), image(2, 0, 0, metadata.Image_Size(100))}, url(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			album := &metadata.Album{Name: proto.String("唱片"), Label: proto.String("Label"), CoverGroup: &metadata.ImageGroup{Image: tc.images}}
			track := playback.TrackFromMetadata("spotify:track:0123456789abcdefghijkl", &metadata.Track{Album: album, Artist: []*metadata.Artist{{Name: proto.String("藝術家")}}})
			if track.ImageURL != tc.want || track.Artist != "藝術家" || track.Album != "唱片" || track.Label != "Label" {
				t.Fatalf("track: %+v, want art %q", track, tc.want)
			}
		})
	}
}
