package playback_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	librespot "github.com/devgianlu/go-librespot"
	playlist4 "github.com/devgianlu/go-librespot/proto/spotify/playlist4"
	"github.com/devgianlu/go-librespot/spclient"
	"google.golang.org/protobuf/proto"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

type playlistTransport func(*http.Request) (*http.Response, error)

func (f playlistTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Exercise the pinned provider's metadata contract without a session or network.
func TestPlaylistContextRevisionContract(t *testing.T) {
	ctx := t.Context()
	payload, err := proto.Marshal(&playlist4.SelectedListContent{
		Revision:   bytes.Repeat([]byte{1}, 20),
		Length:     proto.Int32(1),
		Attributes: &playlist4.ListAttributes{Name: proto.String("Fixture playlist")},
		Contents:   &playlist4.ListItems{Pos: proto.Int32(0), Truncated: proto.Bool(false), Items: []*playlist4.Item{{Uri: proto.String("spotify:track:0123456789012345678901"), Attributes: &playlist4.ItemAttributes{}}}, MetaItems: []*playlist4.MetaItem{{Attributes: &playlist4.ListAttributes{}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: playlistTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(payload)), Request: r}, nil
	})}
	sp, err := spclient.NewSpclient(ctx, &librespot.NullLogger{}, client,
		func(context.Context) string { return "offline.invalid:443" },
		func(context.Context, bool) (string, error) { return "offline-fixture", nil }, "fixture-device", "fixture-client")
	if err != nil {
		t.Fatal(err)
	}
	id, err := librespot.SpotifyIdFromUri("spotify:playlist:0123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	data, err := sp.PlaylistContext(ctx, *id)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := spclient.NewContextResolver(ctx, &librespot.NullLogger{}, sp, data)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Metadata()["playlist.revision"] == "" {
		t.Fatalf("expected revision key used by Resolve; fixture metadata: %v", resolved.Metadata())
	}
	latest, err := sp.PlaylistContext(ctx, *id)
	if err != nil {
		t.Fatal(err)
	}
	if err := playback.ValidatePlaylistRevision(resolved.Metadata()["playlist.revision"], latest.GetMetadata()["playlist.revision"]); err != nil {
		t.Fatalf("unchanged offline playlist rejected: %v", err)
	}
}

func TestValidatePlaylistRevision(t *testing.T) {
	for _, tc := range []struct {
		name, before, after, want string
		sentinel                  error
	}{
		{"unchanged", "rev-a", "rev-a", "", nil},
		{"changed", "rev-a", "rev-b", "playlist changed during resolution", music.ErrPlaylistChanged},
		{"missing initial", "", "rev-b", "playlist revision unavailable", music.ErrPlaylistRevisionUnavailable},
		{"missing latest", "rev-a", "", "playlist revision unavailable", music.ErrPlaylistRevisionUnavailable},
		{"missing both", "", "", "playlist revision unavailable", music.ErrPlaylistRevisionUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := playback.ValidatePlaylistRevision(tc.before, tc.after)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) || !errors.Is(err, tc.sentinel) {
				t.Fatalf("got %v, want %q and %v", err, tc.want, tc.sentinel)
			}
		})
	}
}
