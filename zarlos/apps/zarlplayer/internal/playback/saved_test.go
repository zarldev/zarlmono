package playback_test

import (
	"context"
	"errors"
	"testing"

	collection "github.com/devgianlu/go-librespot/proto/spotify/collection/v2"
	ext "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

type savedFake struct {
	pages map[string]*collection.PageResponse
	calls int
	err   error
}

func (f *savedFake) CollectionPage(_ context.Context, _, _, token string, _ int) (*collection.PageResponse, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.pages[token], nil
}
func (f *savedFake) ExtendedMetadata(context.Context, *ext.BatchedEntityRequest) (*ext.BatchedExtensionResponse, error) {
	return nil, errors.New("metadata failure")
}
func TestDiscoverSavedEmptyAndFailures(t *testing.T) {
	ctx := t.Context()
	f := &savedFake{pages: map[string]*collection.PageResponse{"": {}}}
	items, err := playback.DiscoverSavedPages(ctx, f, "user", "artists")
	if err != nil || len(items) != 0 {
		t.Fatalf("empty: %v %v", items, err)
	}
	uri := "spotify:artist:0123456789012345678901"
	f.pages = map[string]*collection.PageResponse{"": {Items: []*collection.CollectionItem{{Uri: uri, IsRemoved: true}}}}
	items, err = playback.DiscoverSavedPages(ctx, f, "user", "artists")
	if err != nil || len(items) != 0 {
		t.Fatalf("removed: %v %v", items, err)
	}
	f.pages = map[string]*collection.PageResponse{"": {Items: []*collection.CollectionItem{{Uri: uri}}}}
	if _, err = playback.DiscoverSavedPages(ctx, f, "user", "artists"); err == nil {
		t.Fatal("metadata error published partial membership")
	}
	f.pages = map[string]*collection.PageResponse{"": {Items: []*collection.CollectionItem{{Uri: "spotify:album:0123456789012345678901"}}}}
	if _, err = playback.DiscoverSavedPages(ctx, f, "user", "artists"); err == nil {
		t.Fatal("wrong type accepted")
	}
	f.pages = map[string]*collection.PageResponse{"": {NextPageToken: "again", Items: []*collection.CollectionItem{{Uri: uri}}}, "again": {NextPageToken: "again", Items: []*collection.CollectionItem{{Uri: uri}}}}
	if _, err = playback.DiscoverSavedPages(ctx, f, "user", "artists"); err == nil {
		t.Fatal("cycle accepted")
	}
	f.pages = map[string]*collection.PageResponse{"": {NextPageToken: "more"}, "more": {}}
	if _, err = playback.DiscoverSavedPages(ctx, f, "user", "artists"); err == nil {
		t.Fatal("empty truncated page accepted")
	}
}
