package music

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ProviderHTTPError contains controlled request metadata, not response bodies.
type ProviderHTTPError struct {
	Status            int
	RetryAfter        time.Duration
	RetryAt           time.Time
	RetryAfterPresent bool
	FromCooldown      bool
	Operation         string
}

func (e *ProviderHTTPError) Error() string       { return fmt.Sprintf("HTTP %d", e.Status) }
func (e *ProviderHTTPError) HTTPStatusCode() int { return e.Status }

// LibraryProvider is optional account-scoped saved-library discovery.
type LibraryProvider interface {
	DiscoverSaved(context.Context, string, string) ([]SavedItem, error)
	Close() error
}

// LibraryAuthorizer optionally supports explicit account authorization.
type LibraryAuthorizer interface {
	Authorize(context.Context, string, func(string)) error
}

// ArtistAlbumPager optionally discovers one artist album page at a time.
type ArtistAlbumPager interface {
	DiscoverArtistAlbumPage(context.Context, string, string, int) (AlbumPage, error)
}

// CatalogSearcher optionally searches the provider catalog for an explicitly
// authorized account. Returned hits are not saved-library memberships.
type CatalogSearcher interface {
	SearchCatalog(context.Context, string, string, int) (CatalogPage, error)
}

// SecretStore is an optional profile vault-unlock storage capability.
type SecretStore interface {
	Lookup(context.Context, string) (string, error)
	Store(context.Context, string, string) error
}

var ErrSecretNotFound = errors.New("keyring: secret not found")
var ErrSecretUnavailable = errors.New("keyring: desktop keyring unavailable")

// LocalArtworkProvider is an explicit opt-in for offline fixture assets only.
type LocalArtworkProvider interface {
	LocalArtwork(context.Context, string) (Artwork, bool, error)
}

// LyricsSource uses domain metadata, never a concrete provider client.
type LyricsSource interface {
	Lyrics(context.Context, Track) (Lyrics, error)
}

// LyricsOffsetSetter is an optional local command; it does not seek playback.
type LyricsOffsetSetter interface {
	SetLyricsOffset(ctx context.Context, trackURI, source string, offsetMS int64) error
}
