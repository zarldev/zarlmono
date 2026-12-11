package music_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestParseCatalogQuery(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
		offset           int
		err              error
	}{
		{name: "trim and preserve filters", text: "  artist:Radiohead  album:OK Computer  ", want: "artist:Radiohead  album:OK Computer", offset: 10},
		{name: "last page", text: "café", want: "café", offset: music.CatalogSearchMaxOffset},
		{name: "empty", text: " \t ", err: music.ErrCatalogQueryInvalid},
		{name: "too long", text: strings.Repeat("x", 513), err: music.ErrCatalogQueryInvalid},
		{name: "invalid UTF8", text: "\xff", err: music.ErrCatalogQueryInvalid},
		{name: "control", text: "foo\nbar", err: music.ErrCatalogQueryInvalid},
		{name: "negative offset", text: "foo", offset: -10, err: music.ErrCatalogQueryInvalid},
		{name: "unaligned offset", text: "foo", offset: 1, err: music.ErrCatalogQueryInvalid},
		{name: "past maximum", text: "foo", offset: music.CatalogSearchMaxOffset + music.CatalogSearchPageSize, err: music.ErrCatalogQueryInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := music.ParseCatalogQuery(tc.text, tc.offset)
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("query=%q err=%v; want %q %v", got, err, tc.want, tc.err)
			}
		})
	}
}

func TestCloneCatalogPageDetachesNestedSlices(t *testing.T) {
	original := music.CatalogPage{Artists: []music.CatalogItem{{Name: "artist", Artists: []music.Artist{{Name: "credit"}}}}, Albums: []music.CatalogItem{{Name: "album", Artists: []music.Artist{{Name: "album credit"}}}}, Tracks: []music.Track{{Title: "track", Artists: []music.Artist{{Name: "track credit"}}}}}
	clone := music.CloneCatalogPage(original)
	clone.Artists[0].Name = "changed"
	clone.Artists[0].Artists[0].Name = "changed"
	clone.Albums[0].Name = "changed"
	clone.Albums[0].Artists[0].Name = "changed"
	clone.Tracks[0].Title = "changed"
	clone.Tracks[0].Artists[0].Name = "changed"
	if original.Artists[0].Name != "artist" || original.Artists[0].Artists[0].Name != "credit" || original.Albums[0].Name != "album" || original.Albums[0].Artists[0].Name != "album credit" || original.Tracks[0].Title != "track" || original.Tracks[0].Artists[0].Name != "track credit" {
		t.Fatalf("clone mutated source: %+v", original)
	}
}
