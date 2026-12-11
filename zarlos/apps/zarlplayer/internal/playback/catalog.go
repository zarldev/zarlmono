package playback

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"

	playlist4 "github.com/devgianlu/go-librespot/proto/spotify/playlist4"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// Discover lists saved playlist references only; it never resolves their tracks.
func (e *Engine) Discover(ctx context.Context) ([]music.Playlist, error) {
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
	var items []*playlist4.Item
	var metas []*playlist4.MetaItem
	for len(items) < 1000 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := s.Spclient().Rootlist(ctx, account, len(items), min(250, 1000-len(items)))
		if err != nil {
			return nil, fmt.Errorf("rootlist: %w", err)
		}
		content := page.GetContents()
		chunk, decorations := content.GetItems(), content.GetMetaItems()
		if len(chunk) != len(decorations) {
			return nil, fmt.Errorf("rootlist: %d items but %d meta items", len(chunk), len(decorations))
		}
		items = append(items, chunk...)
		metas = append(metas, decorations...)
		if !content.GetTruncated() {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return DecodeCatalog(items, metas)
		}
		if len(chunk) == 0 {
			return nil, errors.New("rootlist: truncated empty page")
		}
	}
	return nil, errors.New("rootlist: exceeds 1000 entries")
}

// DecodeCatalog keeps rootlist ordering and the first occurrence of each URI.
// Status holds the folder path for the metadata index, not a snapshot freshness state.
func DecodeCatalog(items []*playlist4.Item, metas []*playlist4.MetaItem) ([]music.Playlist, error) {
	if len(items) != len(metas) {
		return nil, errors.New("rootlist: mismatched items and metadata")
	}
	var out []music.Playlist
	var folders []string
	seen := make(map[string]bool)
	for i, item := range items {
		if item == nil {
			return nil, fmt.Errorf("rootlist: nil item at %d", i)
		}
		uri := item.GetUri()
		switch {
		case strings.HasPrefix(uri, "spotify:start-group:"):
			rest := strings.TrimPrefix(uri, "spotify:start-group:")
			_, name, ok := strings.Cut(rest, ":")
			if !ok {
				name = rest
			}
			if decoded, err := url.QueryUnescape(name); err == nil {
				name = decoded
			}
			folders = append(folders, name)
		case strings.HasPrefix(uri, "spotify:end-group:"):
			if len(folders) > 0 {
				folders = folders[:len(folders)-1]
			}
		case strings.HasPrefix(uri, "spotify:playlist:"):
			if len(strings.TrimPrefix(uri, "spotify:playlist:")) == 0 || seen[uri] {
				continue
			}
			meta := metas[i]
			// Decorations are optional provider metadata, not evidence that the
			// playlist reference is invalid. Protobuf getters are nil-safe.
			// Preserve the URI with a visible fallback, without per-entry fetches.
			attrs := meta.GetAttributes()
			name := attrs.GetName()
			if strings.TrimSpace(name) == "" {
				name = uri
			}
			seen[uri] = true
			out = append(out, music.Playlist{ID: uri, Name: name, Description: attrs.GetDescription(), Version: hex.EncodeToString(meta.GetRevision()), Status: strings.Join(folders, " / ")})
		}
	}
	return out, nil
}
