package playback_test

import (
	"context"
	"testing"

	ext "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

type rawMetadataProvider struct {
	uri      string
	calls    int
	response *ext.BatchedExtensionResponse
}

func (p *rawMetadataProvider) ExtendedMetadata(_ context.Context, req *ext.BatchedEntityRequest) (*ext.BatchedExtensionResponse, error) {
	p.calls++
	if len(req.GetEntityRequest()) != 1 || req.GetEntityRequest()[0].GetEntityUri() != p.uri {
		panic("unexpected dedup request")
	}
	return p.response, nil
}

func TestRawTrackMetadataDoesNotCache(t *testing.T) {
	uri := "spotify:track:0123456789012345678901"
	payload, err := anypb.New(&metadata.Track{Name: proto.String("raw")})
	if err != nil {
		t.Fatal(err)
	}
	sp := &rawMetadataProvider{uri: uri, response: &ext.BatchedExtensionResponse{ExtendedMetadata: []*ext.EntityExtensionDataArray{{ExtensionKind: ext.ExtensionKind_TRACK_V4, ExtensionData: []*ext.EntityExtensionData{{EntityUri: uri, Header: &ext.EntityExtensionDataHeader{StatusCode: 200}, ExtensionData: payload}}}}}}
	for range 2 {
		tracks, err := playback.FetchTrackMetadataFrom(t.Context(), sp, []string{uri, uri})
		if err != nil || len(tracks) != 2 || tracks[0].Title != "raw" {
			t.Fatalf("raw fetch: %+v %v", tracks, err)
		}
	}
	if sp.calls != 2 {
		t.Fatalf("raw reads = %d, want 2", sp.calls)
	}
	if _, err := playback.FetchTrackMetadataFrom(t.Context(), sp, []string{"spotify:track:short"}); err == nil {
		t.Fatal("accepted invalid URI")
	}
}
