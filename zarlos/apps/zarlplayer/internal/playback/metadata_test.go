package playback_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	ext "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

func TestDecodeBatch(t *testing.T) {
	uris := []string{"spotify:track:one", "spotify:track:two"}
	response := &ext.BatchedExtensionResponse{}
	group := &ext.EntityExtensionDataArray{ExtensionKind: ext.ExtensionKind_TRACK_V4}
	response.ExtendedMetadata = []*ext.EntityExtensionDataArray{group}
	// Out-of-order entities must be matched by URI rather than response position.
	for _, uri := range []string{uris[1], uris[0]} {
		data, err := anypb.New(&metadata.Track{Name: proto.String(uri)})
		if err != nil {
			t.Fatal(err)
		}
		group.ExtensionData = append(group.ExtensionData, &ext.EntityExtensionData{EntityUri: uri, Header: &ext.EntityExtensionDataHeader{StatusCode: 200}, ExtensionData: data})
	}
	got, err := playback.DecodeTrackMetadataBatch(uris, response)
	if err != nil || len(got) != 2 || got[uris[0]].Title != uris[0] {
		t.Fatalf("batch parse: %v %v", got, err)
	}
	group.ExtensionData = group.GetExtensionData()[:1]
	if _, err := playback.DecodeTrackMetadataBatch(uris, response); err == nil {
		t.Fatal("partial response accepted")
	}
	group.ExtensionData[0].Header.StatusCode = 429
	if _, err := playback.DecodeTrackMetadataBatch([]string{uris[1]}, response); err == nil {
		t.Fatal("failed entity accepted")
	}
}

func TestCooldownAcrossCalls(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client := &http.Client{Transport: playback.NewCooldownTransport(http.DefaultTransport, "")}
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	if _, err := client.Do(req); err == nil {
		t.Fatal("cooldown did not respect cancellation")
	}
	if calls != 1 {
		t.Fatalf("request sent during cooldown: %d", calls)
	}
	// A malformed overflow value falls back to a bounded delay; 999 seconds
	// must not be shortened. Both are observable through a short request deadline.
	for _, retryAfter := range []string{"999999999999999999999", "999"} {
		limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", retryAfter)
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		other := &http.Client{Transport: playback.NewCooldownTransport(http.DefaultTransport, "")}
		first, err := other.Get(limited.URL)
		if err != nil {
			limited.Close()
			t.Fatal(err)
		}
		first.Body.Close()
		deadline, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
		request, err := http.NewRequestWithContext(deadline, http.MethodGet, limited.URL, nil)
		if err != nil {
			stop()
			limited.Close()
			t.Fatal(err)
		}
		_, err = other.Do(request)
		stop()
		limited.Close()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Retry-After %q ignored: %v", retryAfter, err)
		}
	}
}
