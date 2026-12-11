package music

import "strings"

// Artist is a verified credit from native track metadata.
type Artist struct {
	URI      string `json:"uri"`
	Name     string `json:"name"`
	ImageURL string `json:"image_url,omitempty"`
}

// ValidSpotifyURI requires a canonical 22-character base62 Spotify identifier.
func ValidSpotifyURI(uri, kind string) bool {
	id, ok := strings.CutPrefix(uri, "spotify:"+kind+":")
	if !ok || len(id) != 22 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

// VerifiedArtists rejects malformed credits and returns a detached, deduplicated slice.
func VerifiedArtists(artists []Artist) []Artist {
	var result []Artist
	seen := make(map[string]bool, len(artists))
	for _, artist := range artists {
		if !ValidSpotifyURI(artist.URI, "artist") || strings.TrimSpace(artist.Name) == "" || seen[artist.URI] {
			continue
		}
		seen[artist.URI] = true
		result = append(result, artist)
	}
	return result
}
