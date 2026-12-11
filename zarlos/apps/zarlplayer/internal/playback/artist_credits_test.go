package playback_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	ext "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const creditsTrackURI = "spotify:track:0123456789abcdefghijkl"

type creditsProvider struct {
	calls    int
	response *ext.BatchedExtensionResponse
	err      error
}

func (f *creditsProvider) ExtendedMetadata(ctx context.Context, req *ext.BatchedEntityRequest) (*ext.BatchedExtensionResponse, error) {
	f.calls++
	if len(req.GetEntityRequest()) != 1 || req.GetEntityRequest()[0].GetEntityUri() != creditsTrackURI || len(req.GetEntityRequest()[0].GetQuery()) != 1 || req.GetEntityRequest()[0].GetQuery()[0].GetExtensionKind() != ext.ExtensionKind_TRACK_V4 {
		panic("unexpected metadata request")
	}
	return f.response, f.err
}
func TestArtistCreditsNativeMetadata(t *testing.T) {
	gid := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	m := &metadata.Track{Name: proto.String("Full title"), Album: &metadata.Album{Name: proto.String("Album"), Label: proto.String("Label")}, Artist: []*metadata.Artist{{Name: proto.String("One"), Gid: gid}, {Name: proto.String("One"), Gid: gid}, {Name: proto.String("Missing")}, {Gid: make([]byte, 16)}}}
	parsed := playback.TrackFromMetadata(creditsTrackURI, m)
	if parsed.Artist != "One, One, Missing, " || len(parsed.Artists) != 1 || !music.ValidSpotifyURI(parsed.Artists[0].URI, "artist") || parsed.Artists[0].Name != "One" {
		t.Fatalf("parsed credits: %+v", parsed)
	}
	data, err := anypb.New(m)
	if err != nil {
		t.Fatal(err)
	}
	provider := &creditsProvider{response: &ext.BatchedExtensionResponse{ExtendedMetadata: []*ext.EntityExtensionDataArray{{ExtensionKind: ext.ExtensionKind_TRACK_V4, ExtensionData: []*ext.EntityExtensionData{{EntityUri: creditsTrackURI, Header: &ext.EntityExtensionDataHeader{StatusCode: 200}, ExtensionData: data}}}}}}
	got, err := playback.FetchTrackMetadataFrom(t.Context(), provider, []string{creditsTrackURI})
	if err != nil || provider.calls != 1 || len(got) != 1 || got[0].Title != "Full title" || got[0].Album != "Album" || got[0].Label != "Label" || len(music.VerifiedArtists(got[0].Artists)) != 1 {
		t.Fatalf("native fetch: %+v %v calls=%d", got, err, provider.calls)
	}
	provider.response = &ext.BatchedExtensionResponse{}
	if _, err := playback.FetchTrackMetadataFrom(t.Context(), provider, []string{creditsTrackURI}); err == nil {
		t.Fatal("accepted incomplete response")
	}
	provider.err = errors.New("provider offline")
	if _, err := playback.FetchTrackMetadataFrom(t.Context(), provider, []string{creditsTrackURI}); err == nil {
		t.Fatal("ignored provider error")
	}
}
func TestArtistCreditsStrictURI(t *testing.T) {
	e := playback.New(t.TempDir())
	for _, uri := range []string{"spotify:track:short", "spotify:album:0123456789abcdefghijkl", "spotify:track:0123456789abcdefghijk!", "spotify:track:0123456789abcdefghijkl:extra"} {
		if _, err := e.ResolveArtistCredits(t.Context(), uri); err == nil {
			t.Fatalf("accepted %q", uri)
		}
	}
	if _, err := e.ResolveArtistCredits(t.Context(), creditsTrackURI); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("disconnected: %v", err)
	}
}
