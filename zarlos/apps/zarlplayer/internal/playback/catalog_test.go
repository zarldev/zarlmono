package playback_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	pb "github.com/devgianlu/go-librespot/proto/spotify/playlist4"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

func catalogItem(uri string, meta *pb.MetaItem) (*pb.Item, *pb.MetaItem) {
	return &pb.Item{Uri: &uri}, meta
}
func TestFlattenCatalog(t *testing.T) {
	name, desc := "Saved", "An actual description"
	items, metas := []*pb.Item{}, []*pb.MetaItem{}
	for _, entry := range []struct {
		uri  string
		meta *pb.MetaItem
	}{
		{"spotify:start-group:1:My+Music", nil},
		{"spotify:start-group:2:Second%2FLevel", nil},
		{"spotify:playlist:abc", &pb.MetaItem{Revision: []byte{0x12, 0xab}, Attributes: &pb.ListAttributes{Name: &name, Description: &desc}}},
		{"spotify:playlist:abc", nil}, // duplicate is ignored
		{"spotify:end-group:2", nil},
		{"spotify:track:other", nil},
		{"spotify:end-group:1", nil},
	} {
		item, meta := catalogItem(entry.uri, entry.meta)
		items, metas = append(items, item), append(metas, meta)
	}
	lists, err := playback.DecodeCatalog(items, metas)
	if err != nil {
		t.Fatal(err)
	}
	if len(lists) != 1 || lists[0].ID != "spotify:playlist:abc" || lists[0].Name != name || lists[0].Description != desc || lists[0].Version != "12ab" || lists[0].Status != "My Music / Second/Level" || len(lists[0].Tracks) != 0 || !lists[0].FetchedAt.IsZero() {
		t.Fatalf("unexpected index: %+v", lists)
	}
}
func TestFlattenCatalogMalformed(t *testing.T) {
	item, _ := catalogItem("spotify:playlist:abc", nil)
	for _, tc := range []struct {
		items []*pb.Item
		metas []*pb.MetaItem
	}{
		{[]*pb.Item{item}, nil},
		{[]*pb.Item{nil}, []*pb.MetaItem{{}}},
	} {
		if _, err := playback.DecodeCatalog(tc.items, tc.metas); err == nil {
			t.Fatalf("expected error: %+v", tc)
		}
	}
}
func TestDiscoverCancelled(t *testing.T) {
	e := playback.New(t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.Discover(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if _, err := e.Discover(t.Context()); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("disconnected: %v", err)
	}
}

// Spotify can return an entry without its requested optional decoration.
// Keep that URI and all neighboring playlists; discovery must not fan out into
// one metadata request per entry merely to fill a name.
func TestFlattenCatalogMissingDecorationDoesNotHideLibrary(t *testing.T) {
	items := make([]*pb.Item, 20)
	metas := make([]*pb.MetaItem, 20)
	for i := range items {
		uri := fmt.Sprintf("spotify:playlist:%022d", i)
		name := fmt.Sprintf("Playlist %d", i)
		items[i] = &pb.Item{Uri: &uri}
		metas[i] = &pb.MetaItem{Attributes: &pb.ListAttributes{Name: &name}}
	}
	for _, missing := range []*pb.MetaItem{nil, {}, {Attributes: &pb.ListAttributes{}}} {
		metas[17] = missing
		lists, err := playback.DecodeCatalog(items, metas)
		if err != nil {
			t.Fatalf("optional decoration failed whole library: %v", err)
		}
		if len(lists) != 20 {
			t.Fatalf("lost rootlist entries: %d", len(lists))
		}
		if lists[17].ID != items[17].GetUri() || lists[17].Name == "" {
			t.Fatalf("missing URI/visible fallback: %+v", lists[17])
		}
		if lists[16].Name != "Playlist 16" || lists[18].Name != "Playlist 18" {
			t.Fatal("neighboring decorations shifted")
		}
	}
}
