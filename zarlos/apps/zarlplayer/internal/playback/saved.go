package playback

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	collection "github.com/devgianlu/go-librespot/proto/spotify/collection/v2"
	ext "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	metadata "github.com/devgianlu/go-librespot/proto/spotify/metadata"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type savedProvider interface {
	CollectionPage(context.Context, string, string, string, int) (*collection.PageResponse, error)
	ExtendedMetadata(context.Context, *ext.BatchedEntityRequest) (*ext.BatchedExtensionResponse, error)
}

// DiscoverSaved reads native collection sets (artists, albums), assumed plural;
// the pinned SDK documents the endpoint but not canonical set identifiers. No
// alternate endpoint or speculative fallback is attempted on failure.
func (e *Engine) DiscoverSaved(ctx context.Context, kind string) ([]music.SavedItem, error) {
	ctx, release := e.metadataContext(ctx)
	defer release()
	e.meta.Lock()
	defer e.meta.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	e.mu.RLock()
	s, closed, account := e.session, e.closed, e.state.Account
	e.mu.RUnlock()
	if closed {
		return nil, errors.New("engine closed")
	}
	if s == nil {
		return nil, errNotConnected
	}
	if account == "" {
		account = s.Username()
	}
	return DiscoverSavedPages(ctx, s.Spclient(), account, kind)
}

// DiscoverSavedPages reads a collection through a provider without requiring an active Engine session.
func DiscoverSavedPages(ctx context.Context, p savedProvider, account, kind string) ([]music.SavedItem, error) {
	if kind != "artists" && kind != "albums" {
		return nil, fmt.Errorf("invalid saved kind %q", kind)
	}
	prefix := "spotify:artist:"
	extension := ext.ExtensionKind_ARTIST_V4
	if kind == "albums" {
		prefix = "spotify:album:"
		extension = ext.ExtensionKind_ALBUM_V4
	}
	var out []music.SavedItem
	positions := map[string]int{}
	tokens := map[string]bool{}
	token := ""
	total := 0
	for range 40 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := p.CollectionPage(ctx, account, kind, token, 250)
		if err != nil {
			return nil, newSavedPageError(kind, err)
		}
		if page == nil {
			return nil, errors.New("nil saved collection page")
		}
		if len(page.GetItems()) > 250 || total+len(page.GetItems()) > 1000 {
			return nil, errors.New("saved collection exceeds page/item limit")
		}
		total += len(page.GetItems())
		for _, entry := range page.GetItems() {
			if entry == nil {
				return nil, errors.New("nil saved collection item")
			}
			uri := entry.GetUri()
			if !strings.HasPrefix(uri, prefix) || len(strings.TrimPrefix(uri, prefix)) != 22 {
				return nil, fmt.Errorf("unexpected %s collection URI %q", kind, uri)
			}
			if entry.GetIsRemoved() {
				if index, ok := positions[uri]; ok {
					out[index].ID = ""
					delete(positions, uri)
				}
				continue
			}
			if _, ok := positions[uri]; ok {
				continue
			}
			positions[uri] = len(out)
			item := music.SavedItem{ID: uri}
			if entry.GetAddedAt() > 0 {
				item.AddedAt = time.UnixMilli(entry.GetAddedAt()).UTC()
			}
			out = append(out, item)
		}
		next := page.GetNextPageToken()
		if next == "" {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			filtered := out[:0]
			for _, item := range out {
				if item.ID != "" {
					filtered = append(filtered, item)
				}
			}
			out = filtered
			for start := 0; start < len(out); start += 50 {
				end := min(start+50, len(out))
				req := &ext.BatchedEntityRequest{}
				for _, item := range out[start:end] {
					req.EntityRequest = append(req.EntityRequest, &ext.EntityRequest{EntityUri: item.ID, Query: []*ext.ExtensionQuery{{ExtensionKind: extension}}})
				}
				response, err := p.ExtendedMetadata(ctx, req)
				if err != nil {
					return nil, fmt.Errorf("saved %s metadata: %w", kind, err)
				}
				resolved, err := decodeSaved(out[start:end], response, kind, extension)
				if err != nil {
					return nil, err
				}
				copy(out[start:end], resolved)
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return out, nil
		}
		if len(page.GetItems()) == 0 {
			return nil, errors.New("empty truncated saved collection page")
		}
		if next == token || tokens[next] {
			return nil, errors.New("cyclic saved collection page token")
		}
		tokens[next] = true
		token = next
		if len(out) >= 1000 {
			return nil, errors.New("saved collection exceeds 1000 items")
		}
	}
	return nil, errors.New("saved collection exceeds 40 pages")
}

func decodeSaved(items []music.SavedItem, response *ext.BatchedExtensionResponse, kind string, extension ext.ExtensionKind) ([]music.SavedItem, error) {
	expected := make(map[string]int, len(items))
	out := append([]music.SavedItem(nil), items...)
	for i, item := range items {
		expected[item.ID] = i
	}
	seen := map[string]bool{}
	for _, group := range response.GetExtendedMetadata() {
		if group.GetExtensionKind() != extension {
			continue
		}
		for _, entry := range group.GetExtensionData() {
			uri := entry.GetEntityUri()
			i, ok := expected[uri]
			if !ok {
				continue
			}
			if seen[uri] || entry.GetHeader().GetStatusCode() != 200 || entry.GetExtensionData() == nil {
				return nil, fmt.Errorf("saved metadata unavailable: %s", uri)
			}
			seen[uri] = true
			if kind == "artists" {
				var artist metadata.Artist
				if err := entry.GetExtensionData().UnmarshalTo(&artist); err != nil {
					return nil, err
				}
				out[i].Name = artist.GetName()
			} else {
				var album metadata.Album
				if err := entry.GetExtensionData().UnmarshalTo(&album); err != nil {
					return nil, err
				}
				out[i].Name = album.GetName()
				for _, artist := range album.GetArtist() {
					if artist.GetName() != "" {
						if out[i].Artist != "" {
							out[i].Artist += ", "
						}
						out[i].Artist += artist.GetName()
					}
					if len(artist.GetGid()) == 16 {
						out[i].ArtistIDs = append(out[i].ArtistIDs, librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeArtist, artist.GetGid()).Uri())
					}
				}
			}
			if out[i].Name == "" {
				out[i].Name = uri
			} // explicitly unknown metadata name
		}
	}
	if len(seen) != len(expected) {
		return nil, errors.New("incomplete saved metadata response")
	}
	return out, nil
}
