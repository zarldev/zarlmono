package demo

import (
	"context"
	"errors"
	"strings"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

var _ music.CatalogSearcher = (*Demo)(nil)

// SearchCatalog searches only the three distinct offline fixture tracks. These
// hits are not saved-library membership or real Spotify catalog results.
func (d *Demo) SearchCatalog(ctx context.Context, account, text string, offset int) (music.CatalogPage, error) {
	if err := ctx.Err(); err != nil {
		return music.CatalogPage{}, err
	}
	query, err := music.ParseCatalogQuery(text, offset)
	if err != nil {
		return music.CatalogPage{}, err
	}
	if account != demoAccount {
		return music.CatalogPage{}, music.ErrInvalidRef
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return music.CatalogPage{}, errors.New("demo closed")
	}

	page := music.CatalogPage{Offset: offset, NextOffset: -1, Complete: true}
	needle := strings.ToLower(query)
	seen := make(map[string]bool)
	matched := 0
	for _, playlist := range d.playlists {
		for _, track := range playlist.Tracks {
			if err := ctx.Err(); err != nil {
				return music.CatalogPage{}, err
			}
			if seen[track.URI] {
				continue
			}
			seen[track.URI] = true
			if !strings.Contains(strings.ToLower(track.Title+" "+track.Artist+" "+track.Album), needle) {
				continue
			}
			if matched >= offset && matched < offset+music.CatalogSearchPageSize {
				page.Tracks = append(page.Tracks, track)
			}
			matched++
		}
	}
	if matched > offset+music.CatalogSearchPageSize && offset+music.CatalogSearchPageSize <= music.CatalogSearchMaxOffset {
		page.NextOffset = offset + music.CatalogSearchPageSize
		page.Complete = false
	}
	return music.CloneCatalogPage(page), nil
}
