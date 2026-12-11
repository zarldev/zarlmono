package demo_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/demo"
)

func TestCatalogSearchOfflineFixture(t *testing.T) {
	d := demo.NewDemo()
	t.Cleanup(func() { _ = d.Close() })
	before, err := d.Get(t.Context(), music.COLLECTION, "saved", music.Query{Parts: music.Metadata})
	if err != nil {
		t.Fatal(err)
	}
	page, err := d.SearchCatalog(t.Context(), "demo", "  signal  ", 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Offset != 0 || page.NextOffset != -1 || !page.Complete || len(page.Artists) != 0 || len(page.Albums) != 0 || len(page.Tracks) != 2 {
		t.Fatalf("unexpected fixture page: %+v", page)
	}
	for _, track := range page.Tracks {
		result, err := d.Get(t.Context(), music.TRACK, track.URI, music.Query{Parts: music.Metadata})
		if err != nil {
			t.Fatalf("search hit cannot be opened: %v", err)
		}
		if result.Value.(music.TrackDetails).Track.URI != track.URI {
			t.Fatalf("wrong track for %s", track.URI)
		}
	}
	page.Tracks[0].Title = "changed"
	again, err := d.SearchCatalog(t.Context(), "demo", "signal", 0)
	if err != nil || again.Tracks[0].Title == "changed" {
		t.Fatalf("search result aliased fixture: %+v, %v", again, err)
	}
	after, err := d.Get(t.Context(), music.COLLECTION, "saved", music.Query{Parts: music.Metadata})
	if err != nil || !reflect.DeepEqual(before.Value, after.Value) {
		t.Fatalf("search modified saved library: %v", err)
	}
}

func TestCatalogSearchValidationAndLifecycle(t *testing.T) {
	d := demo.NewDemo()
	t.Cleanup(func() { _ = d.Close() })
	for _, tc := range []struct {
		text   string
		offset int
	}{
		{"", 0}, {"\x00bad", 0}, {strings.Repeat("x", 513), 0}, {"fixture", -1}, {"fixture", 1}, {"fixture", 1010},
	} {
		if _, err := d.SearchCatalog(t.Context(), "demo", tc.text, tc.offset); !errors.Is(err, music.ErrCatalogQueryInvalid) {
			t.Fatalf("query %q offset %d: %v", tc.text, tc.offset, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.SearchCatalog(ctx, "demo", "signal", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled search: %v", err)
	}
	if _, err := d.SearchCatalog(t.Context(), "other", "signal", 0); !errors.Is(err, music.ErrInvalidRef) {
		t.Fatalf("foreign account: %v", err)
	}
	page, err := d.SearchCatalog(t.Context(), "demo", "signal", 1000)
	if err != nil || len(page.Tracks) != 0 || !page.Complete || page.NextOffset != -1 || page.Offset != 1000 {
		t.Fatalf("last bounded page: %+v, %v", page, err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SearchCatalog(t.Context(), "demo", "signal", 0); err == nil {
		t.Fatal("closed demo allowed search")
	}
}
