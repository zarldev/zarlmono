package libraryauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	catalogTypes  = "artist,album,track"
	catalogPath   = "/v1/search"
	catalogArtist = "artist"
	catalogAlbum  = "album"
	catalogTrack  = "track"
	catalogLimit  = "limit"
	catalogOffset = "offset"
)

// searchGroup retains the distinction between an absent paging field and its zero value.
type searchGroup struct {
	Items  []json.RawMessage `json:"items"`
	Next   *string           `json:"next"`
	Offset *int              `json:"offset"`
	Limit  *int              `json:"limit"`
	Total  *int              `json:"total"`
}

type searchEntity struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Artists    []searchCredit  `json:"artists"`
	Images     []providerImage `json:"images"`
	Release    string          `json:"release_date"`
	DurationMS int64           `json:"duration_ms"`
	IsPlayable *bool           `json:"is_playable"`
	Album      struct {
		ID      string          `json:"id"`
		Name    string          `json:"name"`
		Images  []providerImage `json:"images"`
		Release string          `json:"release_date"`
	} `json:"album"`
}

type searchCredit struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func searchID(kind, id string) string {
	uri := "spotify:" + kind + ":" + id
	if !music.ValidSpotifyURI(uri, kind) {
		return ""
	}
	return uri
}

func searchCredits(raw []searchCredit) []music.Artist {
	credits := make([]music.Artist, 0, len(raw))
	for _, a := range raw {
		if uri := searchID(catalogArtist, a.ID); uri != "" && a.Name != "" {
			credits = append(credits, music.Artist{URI: uri, Name: a.Name})
		}
	}
	return music.VerifiedArtists(credits)
}

// searchNext validates provider paging metadata only; the returned URL is never fetched.
func searchNext(raw, query, kind string, expected int) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != spotifyScheme || u.Host != spotifyAPIHost || u.User != nil || u.Opaque != "" || u.Path != catalogPath || u.EscapedPath() != catalogPath || u.Fragment != "" || strings.Contains(raw, "#") {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for key, values := range q {
		if len(values) != 1 {
			return false
		}
		switch key {
		case "q", "query", "type", catalogLimit, catalogOffset, "market", "include_external":
		default:
			return false
		}
	}
	if len(q["q"])+len(q["query"]) != 1 || len(q["type"]) != 1 || len(q[catalogLimit]) != 1 || len(q[catalogOffset]) != 1 {
		return false
	}
	terms := strings.Split(q.Get("type"), ",")
	seen := make(map[string]bool, len(terms))
	for _, term := range terms {
		if (term != catalogArtist && term != catalogAlbum && term != catalogTrack) || seen[term] {
			return false
		}
		seen[term] = true
	}
	offset, err := strconv.Atoi(q.Get(catalogOffset))
	return err == nil && offset == expected && (q.Get("q") == query || q.Get("query") == query) && seen[kind] && q.Get(catalogLimit) == "10"
}

func (g searchGroup) validate(query, kind string, offset int) (bool, error) {
	if g.Items == nil || g.Offset == nil || *g.Offset != offset || g.Limit == nil || *g.Limit != music.CatalogSearchPageSize || g.Total == nil || *g.Total < 0 || len(g.Items) > music.CatalogSearchPageSize {
		return false, errResponse
	}
	if g.Next == nil {
		return false, nil
	}
	if *g.Next == "" || len(g.Items) == 0 || !searchNext(*g.Next, query, kind, offset+music.CatalogSearchPageSize) {
		return false, errResponse
	}
	return true, nil
}

// SearchCatalog returns one authenticated page of public catalog hits without
// changing saved membership or following provider-supplied pagination URLs.
func (c *Client) SearchCatalog(ctx context.Context, nativeAccount, query string, offset int) (music.CatalogPage, error) {
	var zero music.CatalogPage
	query, err := music.ParseCatalogQuery(query, offset)
	if err != nil {
		return zero, err
	}
	access, err := c.token(ctx, nativeAccount)
	if err != nil {
		return zero, err
	}
	params := url.Values{"q": {query}, "type": {catalogTypes}, catalogLimit: {"10"}, catalogOffset: {strconv.Itoa(offset)}}
	var body struct {
		Artists *searchGroup `json:"artists"`
		Albums  *searchGroup `json:"albums"`
		Tracks  *searchGroup `json:"tracks"`
	}
	if err := c.get(ctx, "https://api.spotify.com"+catalogPath+"?"+params.Encode(), access, &body); err != nil {
		if errors.Is(err, errResponse) {
			return zero, fmt.Errorf("%w: catalog search decode", err)
		}
		return zero, err
	}
	if body.Artists == nil || body.Albums == nil || body.Tracks == nil {
		return zero, fmt.Errorf("%w: catalog search groups", errResponse)
	}
	page := music.CatalogPage{Artists: []music.CatalogItem{}, Albums: []music.CatalogItem{}, Tracks: []music.Track{}, Offset: offset, NextOffset: -1, Complete: true}
	for _, group := range []struct {
		kind string
		data *searchGroup
	}{{catalogArtist, body.Artists}, {catalogAlbum, body.Albums}, {catalogTrack, body.Tracks}} {
		next, err := group.data.validate(query, group.kind, offset)
		if err != nil {
			return zero, fmt.Errorf("%w: catalog search pagination", err)
		}
		if next && offset < music.CatalogSearchMaxOffset {
			page.NextOffset, page.Complete = offset+music.CatalogSearchPageSize, false
		}
	}
	for _, group := range []struct {
		kind string
		data *searchGroup
	}{{catalogArtist, body.Artists}, {catalogAlbum, body.Albums}, {catalogTrack, body.Tracks}} {
		for _, raw := range group.data.Items {
			if string(raw) == "null" {
				continue
			}
			var v searchEntity
			if err := json.Unmarshal(raw, &v); err != nil {
				return zero, fmt.Errorf("%w: catalog search item", errResponse)
			}
			if v.Name == "" || (v.IsPlayable != nil && !*v.IsPlayable) {
				continue
			}
			uri := searchID(group.kind, v.ID)
			if uri == "" {
				return zero, fmt.Errorf("%w: catalog search identity", errResponse)
			}
			if group.kind == catalogArtist {
				page.Artists = append(page.Artists, music.CatalogItem{Ref: music.Ref{Kind: music.ARTIST, ID: uri}, Name: v.Name, ImageURL: imageURL(v.Images)})
				continue
			}
			credits := searchCredits(v.Artists)
			if group.kind == catalogAlbum {
				item := music.CatalogItem{Ref: music.Ref{Kind: music.ALBUM, ID: uri}, Name: v.Name, Artists: credits, ImageURL: imageURL(v.Images), Released: v.Release}
				for _, a := range credits {
					if item.Artist != "" {
						item.Artist += ", "
					}
					item.Artist += a.Name
				}
				page.Albums = append(page.Albums, item)
				continue
			}
			if v.DurationMS < 0 || v.DurationMS > 86_400_000 {
				return zero, fmt.Errorf("%w: catalog search duration", errResponse)
			}
			albumURI := searchID(catalogAlbum, v.Album.ID)
			if albumURI == "" || v.Album.Name == "" {
				continue // Unavailable album prevents opening this track reliably.
			}
			track := music.Track{URI: uri, Title: v.Name, Artists: credits, Album: v.Album.Name, AlbumURI: albumURI, Released: v.Album.Release, ImageURL: imageURL(v.Album.Images), DurationMS: v.DurationMS}
			for _, a := range credits {
				if track.Artist != "" {
					track.Artist += ", "
				}
				track.Artist += a.Name
			}
			page.Tracks = append(page.Tracks, track)
		}
	}
	return page, nil
}
