package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func pagedArtist(t *testing.T, s *sortSafetyService) *driver {
	t.Helper()
	s.collections.Artists = []music.SavedItem{{ID: externalArtistOne, Name: "Artist Fixture"}}
	s.collections.ArtistState = "ready"
	d := sortSafetyDriver(t, s)
	d.key("tab")
	return d
}

func TestLocalPagesExpandThroughGetAndMissPreservesDemandCursor(t *testing.T) {
	s := &sortSafetyService{initial: music.Memory}
	d := pagedArtist(t, s)
	next := sortSafetyStep(d, sortSafetyPress(d, "enter"))
	if next == nil || !sortSafetyRow(d.view(), "Z 00") {
		t.Fatal("cached first page did not schedule local continuation")
	}
	for _, offset := range []int{10, 20} {
		next = sortSafetyStep(d, next)
		if len(s.queries) != offset/10+1 || s.queries[len(s.queries)-1].Offset != offset || s.queries[len(s.queries)-1].Policy != music.LocalOnly || next == nil {
			t.Fatalf("local continuation at %d: %+v", offset, s.queries)
		}
	}
	if !sortSafetyRow(d.view(), "Z 00") || !sortSafetyOrder(d.view(), "A 10", "A 20", "Z 00") {
		t.Fatalf("sorted append lost selection/order:\n%s", d.view())
	}
	next = sortSafetyStep(d, next)
	if next != nil || len(s.queries) != 4 || s.queries[3].Offset != 30 || s.queries[3].Policy != music.LocalOnly {
		t.Fatalf("cache miss consumed cursor: %+v", s.queries)
	}
	for range 3 {
		d.pulse()
	}
	if len(s.queries) != 4 {
		t.Fatalf("idle cache miss repeated Get: %+v", s.queries)
	}
	for range 29 {
		d.key("j")
	}
	remainingPageTick(d)
	if len(s.queries) != 5 || s.queries[4].Offset != 30 || s.queries[4].Policy != music.PreferLocal {
		t.Fatalf("demand Get policy/cursor: %+v", s.queries)
	}
}

func TestProviderFirstPageStaysLazyAndSortControlsArePresentationOnly(t *testing.T) {
	s := &sortSafetyService{initial: music.Provider}
	d := pagedArtist(t, s)
	next := sortSafetyStep(d, sortSafetyPress(d, "enter"))
	if next != nil || len(s.queries) != 1 {
		t.Fatal("provider first page triggered automatic local probing")
	}
	d.key("t")
	if !sortSafetyRow(d.view(), "Z 00") || !sortSafetyOrder(d.view(), "Z 09", "Z 00") || len(s.queries) != 1 {
		t.Fatalf("artist sort mutated source or caused retrieval:\n%s", d.view())
	}
	d.key("f")
	d.key("t")
	d.key("f")
	if !sortSafetyOrder(d.view(), "Z 09", "Z 00") {
		t.Fatal("art overlay sorted catalog")
	}
	d.key("s")
	d.key("t")
	d.has("t")
	d.key("esc")
	if !sortSafetyOrder(d.view(), "Z 09", "Z 00") {
		t.Fatal("text input sorted catalog")
	}
	d.key("t")
	if !sortSafetyOrder(d.view(), "Z 00", "Z 09") || len(s.queries) != 1 {
		t.Fatal("artist original order not restored")
	}
	d.key("h")
	foundSortHelp := false
	for range 12 {
		if strings.Contains(strings.Join(strings.Fields(d.view()), " "), "t sort artists/albums") {
			foundSortHelp = true
			break
		}
		d.key("pgdown")
	}
	if !foundSortHelp {
		t.Fatalf("sort shortcut absent from public help: %s", d.view())
	}
}

func TestHomeSortIndependentColumnsStableTiesAndSelection(t *testing.T) {
	s := &sortSafetyService{}
	s.collections = music.Collections{Artists: []music.SavedItem{{ID: "z", Name: "zED"}, {ID: "a", Name: "alpha"}, {ID: "tie", Name: "Alpha"}}, Albums: []music.SavedItem{{ID: "z", Name: "Zed"}, {ID: "a", Name: "Alpha"}}, ArtistState: "ready", AlbumState: "ready"}
	s.library = []music.Playlist{{ID: "playlist-z", Name: "Playlist Z"}, {ID: "playlist-a", Name: "Playlist A"}}
	d := sortSafetyDriver(t, s)
	d.key("tab")
	if !sortSafetyOrder(sortSafetyColumn(d.view(), 1), "alpha", "Alpha", "zED") {
		t.Fatalf("default A-Z/stable ties:\n%s", d.view())
	}
	d.key("t")
	if !sortSafetyRow(d.view(), "alpha") || !sortSafetyOrder(sortSafetyColumn(d.view(), 1), "zED", "alpha", "Alpha") || len(s.collections.Artists) != 3 || s.collections.Artists[0].ID != "z" {
		t.Fatal("home sort changed selection or source")
	}
	d.key("t")
	if !sortSafetyOrder(sortSafetyColumn(d.view(), 1), "zED", "alpha", "Alpha") || !sortSafetyOrder(sortSafetyColumn(d.view(), 2), "Alpha", "Zed") {
		t.Fatal("original order or independent album sort broken")
	}
	d.key("left")
	before := d.view()
	d.key("t")
	if !strings.Contains(before, "Playlist Z") || !sortSafetyOrder(d.view(), "Playlist Z", "Playlist A") {
		t.Fatal("playlist sorting changed")
	}
}

func TestCached429FirstPageExpandsWithoutLosingWarning(t *testing.T) {
	s := &sortSafetyService{initial: music.Local, problem: &music.Problem{HTTPStatus: 429}}
	d := pagedArtist(t, s)
	next := sortSafetyStep(d, sortSafetyPress(d, "enter"))
	if next == nil || !strings.Contains(d.view(), "429") {
		t.Fatal("cached rate-limited page did not expose warning and continue")
	}
	for _, offset := range []int{10, 20} {
		next = sortSafetyStep(d, next)
		if next == nil || !strings.Contains(d.view(), "429") || s.queries[len(s.queries)-1].Offset != offset {
			t.Fatalf("local continuation lost warning: %+v", s.queries)
		}
	}
	next = sortSafetyStep(d, next)
	if next != nil || !strings.Contains(d.view(), "429") || len(s.queries) != 4 || !sortSafetyRow(d.view(), "Z 00") {
		t.Fatalf("miss erased warning/cursor or retried: %+v", s.queries)
	}
}
