package music

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// CatalogSearchID identifies an explicit online search, never saved membership.
	CatalogSearchID = "catalog-search"
	// CatalogSearchPageSize is Spotify's supported maximum per result type.
	CatalogSearchPageSize = 10
	// CatalogSearchMaxOffset bounds provider pagination and user-driven browsing.
	CatalogSearchMaxOffset = 1000
)

// ErrCatalogQueryInvalid identifies an empty, oversized or malformed search.
var ErrCatalogQueryInvalid = errors.New("invalid catalog search query")

// CatalogItem is a provider search hit, not a saved-library membership or an
// inferred track credit. Ref identifies the artist or album that can be opened.
type CatalogItem struct {
	Ref      Ref
	Name     string
	Artist   string
	Artists  []Artist
	ImageURL string
	Released string
}

// CatalogPage is one bounded, provider-ordered page of mixed search results.
// NextOffset is -1 when complete. Callers own the returned slices; searching
// does not follow artists, save albums, or add tracks to the user's library.
type CatalogPage struct {
	Artists    []CatalogItem
	Albums     []CatalogItem
	Tracks     []Track
	Offset     int
	NextOffset int
	Complete   bool
}

func (CatalogPage) entity() {}

// CloneCatalogPage detaches all mutable search-hit and track metadata slices.
func CloneCatalogPage(page CatalogPage) CatalogPage {
	page.Artists = slices.Clone(page.Artists)
	for i := range page.Artists {
		page.Artists[i].Artists = slices.Clone(page.Artists[i].Artists)
	}
	page.Albums = slices.Clone(page.Albums)
	for i := range page.Albums {
		page.Albums[i].Artists = slices.Clone(page.Albums[i].Artists)
	}
	page.Tracks = CloneTracks(page.Tracks)
	return page
}

// ParseCatalogQuery validates user search text and an independently requested
// page offset. Interior spaces and Spotify field-filter syntax are preserved.
func ParseCatalogQuery(text string, offset int) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 512 || !utf8.ValidString(text) || strings.IndexFunc(text, unicode.IsControl) >= 0 || offset < 0 || offset > CatalogSearchMaxOffset || offset%CatalogSearchPageSize != 0 {
		return "", ErrCatalogQueryInvalid
	}
	return text, nil
}
