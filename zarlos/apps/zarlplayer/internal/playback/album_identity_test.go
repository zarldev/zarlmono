package playback_test

import (
	"testing"

	librespot "github.com/devgianlu/go-librespot"
	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

func TestTrackAlbumIdentityFromMetadata(t *testing.T) {
	gid := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	name, label, title, artist := "Mixed CASE Album", "Label CASE", "Track CASE", "Artist CASE"
	m := &metadata.Track{Name: &title, Album: &metadata.Album{Gid: gid, Name: &name, Label: &label}, Artist: []*metadata.Artist{{Name: &artist, Gid: gid}}}
	uri := "spotify:track:0123456789ABCDEFGHIJKL"
	got := playback.TrackFromMetadata(uri, m)
	expected := librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeAlbum, gid).Uri()
	if got.AlbumURI != expected || got.Album != name || got.Label != label || got.Title != title || got.Artist != artist || len(got.Artists) != 1 {
		t.Fatalf("metadata identity or display fields lost: %+v; want album %q", got, expected)
	}
	for _, invalid := range [][]byte{nil, {}, {1, 2, 3}, make([]byte, 17)} {
		m.Album.Gid = invalid
		if got := playback.TrackFromMetadata(uri, m); got.AlbumURI != "" || got.Album != name {
			t.Fatalf("invalid GID fabricated identity: %+v", got)
		}
	}
	m.Album = nil
	if got := playback.TrackFromMetadata(uri, m); got.AlbumURI != "" {
		t.Fatalf("missing album fabricated identity: %+v", got)
	}
}
