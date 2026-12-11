package music_test

import (
	"errors"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestResourceRefsRetainExactIdentity(t *testing.T) {
	id := "AbCdef0123456789GhIjKl"
	for _, k := range []music.Kind{music.TRACK, music.LYRICS} {
		ref, err := (music.Ref{Kind: k, ID: id}).Canonical()
		if err != nil || ref.ID != "spotify:track:"+id || ref.Kind != k {
			t.Fatalf("%s: %+v %v", k, ref, err)
		}
	}
	image := "https://images.example/path/A.png?token=B"
	art, err := (music.Ref{Kind: music.ARTWORK, ID: image}).Canonical()
	if err != nil || art.ID != image {
		t.Fatalf("asset identity: %+v %v", art, err)
	}
	for _, bad := range []string{"file:///etc/passwd", "https://user:pass@images.example/x", "https://images.example/x#fragment", "javascript:alert(1)"} {
		if _, err := (music.Ref{Kind: music.ARTWORK, ID: bad}).Canonical(); !errors.Is(err, music.ErrInvalidRef) {
			t.Fatalf("accepted %q: %v", bad, err)
		}
	}
	if _, err := (music.Ref{Kind: music.LYRICS, ID: "spotify:track:" + id[:21] + "-"}).Canonical(); !errors.Is(err, music.ErrInvalidRef) {
		t.Fatalf("invalid track: %v", err)
	}
}
