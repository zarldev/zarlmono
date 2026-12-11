package playback_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"

	librespot "github.com/devgianlu/go-librespot"
	playlist4 "github.com/devgianlu/go-librespot/proto/spotify/playlist4"
	"github.com/devgianlu/go-librespot/spclient"
	"google.golang.org/protobuf/proto"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

type entryTransport func(*http.Request) (*http.Response, error)

func (f entryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Pin the metadata emitted by the provider from a playlist item's timestamp.
func TestPlaylistEntryTimestampContract(t *testing.T) {
	ctx := t.Context()
	payload, err := proto.Marshal(&playlist4.SelectedListContent{
		Revision: bytes.Repeat([]byte{1}, 20), Length: proto.Int32(1),
		Attributes: &playlist4.ListAttributes{Name: proto.String("Fixture")},
		Contents:   &playlist4.ListItems{Pos: proto.Int32(0), Truncated: proto.Bool(false), Items: []*playlist4.Item{{Uri: proto.String("spotify:track:0123456789012345678901"), Attributes: &playlist4.ItemAttributes{Timestamp: proto.Int64(1700000000000)}}}, MetaItems: []*playlist4.MetaItem{{Attributes: &playlist4.ListAttributes{}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: entryTransport(func(r *http.Request) (*http.Response, error) {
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
	items, err := resolved.Page(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items: %v", items)
	}
	meta := items[0].GetMetadata()
	if meta["added_at"] != "1700000000000" {
		t.Fatalf("provider added_at in Unix milliseconds: %v", meta)
	}
	entry := playback.PlaylistEntry(items[0].GetUri(), meta)
	if entry.AddedAt.UnixMilli() != 1700000000000 {
		t.Fatalf("entry: %+v", entry)
	}
}

func TestPlaylistEntryInvalidDate(t *testing.T) {
	for _, raw := range []string{"", "0", "1700000000", "-1700000000000", "not-a-date", "999999999999999999999", "4102444800000"} {
		if got := playback.PlaylistEntry("same", map[string]string{"added_at": raw}); !got.AddedAt.IsZero() {
			t.Errorf("%q: %+v", raw, got)
		}
	}
	if got := playback.PlaylistEntry("same", nil); !got.AddedAt.IsZero() {
		t.Fatalf("missing timestamp: %+v", got)
	}
	first := playback.PlaylistEntry("same", map[string]string{"added_at": "1700000000000"})
	second := playback.PlaylistEntry("same", map[string]string{"added_at": "1700000100000"})
	if first.AddedAt.Equal(second.AddedAt) {
		t.Fatal("duplicate URI entries lost their individual dates")
	}
}
