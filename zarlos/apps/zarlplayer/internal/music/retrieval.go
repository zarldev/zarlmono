package music

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
)

type Kind string

const (
	ALBUM      Kind = "album"
	TRACK      Kind = "track"
	ARTIST     Kind = "artist"
	PLAYLIST   Kind = "playlist"
	ARTWORK    Kind = "artwork"
	LYRICS     Kind = "lyrics"
	COLLECTION Kind = "collection"
	LOGS       Kind = "logs"
)

var ErrUnsupported = errors.New("entity kind not yet supported")
var ErrInvalidRef = errors.New("invalid entity reference")

type Ref struct {
	Kind Kind
	ID   string
	// Provider is empty for legacy Spotify references; nonempty identifies an opaque provider namespace.
	Provider string
}

func (r Ref) Canonical() (Ref, error) {
	if r.Provider != "" {
		if r.Provider == "spotify" || len(r.Provider) > 64 || strings.IndexFunc(r.Provider, func(ch rune) bool { return (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' }) >= 0 || len(r.ID) == 0 || len(r.ID) > 512 || strings.IndexFunc(r.ID, func(ch rune) bool { return ch < 32 || ch == 127 }) >= 0 {
			return Ref{}, ErrInvalidRef
		}
		switch r.Kind {
		case ALBUM, TRACK, ARTIST, PLAYLIST, LYRICS:
		default:
			return Ref{}, ErrUnsupported
		}
		return r, nil
	}
	if r.Kind == ARTWORK {
		u, err := url.Parse(r.ID)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Fragment != "" {
			return Ref{}, ErrInvalidRef
		}
		return r, nil // The supplied URL is the asset identity.
	}
	kind := r.Kind
	if kind == LYRICS {
		kind = TRACK // Lyrics are a relation of an exact track.
	}
	if r.Kind == COLLECTION && (r.ID == "saved" || r.ID == "search" || r.ID == "last-played" || r.ID == CatalogSearchID) {
		return r, nil
	}
	if r.Kind == LOGS {
		if r.ID != "runtime" {
			return Ref{}, ErrInvalidRef
		}
		return r, nil
	}
	switch kind {
	case ALBUM, TRACK, ARTIST, PLAYLIST, COLLECTION:
	default:
		return Ref{}, ErrUnsupported
	}
	id := r.ID
	prefix := "spotify:" + string(kind) + ":"
	id = strings.TrimPrefix(id, prefix)
	if len(id) != 22 {
		return Ref{}, ErrInvalidRef
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return Ref{}, ErrInvalidRef
		}
	}
	return Ref{Kind: r.Kind, ID: prefix + id}, nil
}

type ReadPolicy uint8

const (
	PreferLocal ReadPolicy = iota
	LocalOnly
	Revalidate
)

type AlbumParts uint8

const (
	Metadata AlbumParts = 1 << iota
	Tracks
	LyricsPart
	ArtworkPart
	ArtistAlbumsPart
)

type Query struct {
	Policy ReadPolicy
	Parts  AlbumParts
	Offset int
	Search string // query text for COLLECTION "search" (local) or CatalogSearchID (explicit provider search)
}
type Layer string

const (
	Memory   Layer = "memory"
	Local    Layer = "local"
	Provider Layer = "provider"
)

type Problem struct {
	Status            string    `json:"Status"` // compatibility display category, never a raw provider error
	Category          string    `json:"Category"`
	HTTPStatus        int       `json:"HTTPStatus"`
	RetryAt           time.Time `json:"RetryAt"`
	Provenance        string    `json:"Provenance"`
	Operation         string    `json:"Operation"`
	FromCooldown      bool      `json:"FromCooldown"`
	RetryAfterPresent bool      `json:"RetryAfterPresent"`
}
type State string

const (
	Ready       State = "ready"
	Stale       State = "stale"
	Pending     State = "pending"
	Partial     State = "partial"
	Unavailable State = "unavailable"
)

type ReadState struct {
	Layer          Layer
	State          State
	VerifiedAt     time.Time
	NextCheck      time.Time
	Parts          AlbumParts
	RefreshProblem *Problem
}
type Entity interface{ entity() }
type Album struct {
	ID, Name, Label, Released, ImageURL string
	Tracks                              []Track
}

// LyricsComponent retains unavailable or stale state without invalidating its track.
type LyricsComponent struct {
	Document  Lyrics
	State     State
	Source    string
	CheckedAt time.Time
	RetryAt   time.Time
	Problem   *Problem
}

type ArtworkComponent struct {
	Ref       Ref
	State     State
	Asset     *Artwork
	Problem   *Problem
	CheckedAt time.Time
}

// Clone isolates the mutable image and diagnostic from other projections.
func (c ArtworkComponent) Clone() ArtworkComponent {
	if c.Asset != nil {
		asset := *c.Asset
		asset.PNG = append([]byte(nil), asset.PNG...)
		c.Asset = &asset
	}
	if c.Problem != nil {
		problem := *c.Problem
		c.Problem = &problem
	}
	return c
}

type TrackDetails struct {
	Track   Track
	Album   Album
	Artists []Artist
	Artwork ArtworkComponent
	Lyrics  LyricsComponent
}

// Clone isolates mutable component slices and diagnostics from service memory.
func (d TrackDetails) Clone() TrackDetails {
	d.Track = CloneTrack(d.Track)
	d.Album.Tracks = CloneTracks(d.Album.Tracks)
	d.Artists = append([]Artist(nil), d.Artists...)
	d.Lyrics.Document.Lines = append([]LyricLine(nil), d.Lyrics.Document.Lines...)
	if d.Lyrics.Problem != nil {
		p := *d.Lyrics.Problem
		d.Lyrics.Problem = &p
	}
	d.Artwork = d.Artwork.Clone()
	return d
}

type ArtistDetails struct {
	Artist Artist
	Albums AlbumPage
}

func (ArtistDetails) entity() {}

type PlaylistDetails struct{ Playlist Playlist }

func (PlaylistDetails) entity() {}

type CollectionDetails struct {
	Playlists       []Playlist
	PlaylistProblem *Problem // independent of saved artists and albums
	Collections     Collections
	Tracks          []Track // local search results
}

func (CollectionDetails) entity() {}

func (TrackDetails) entity() {}

type LyricsDetails struct{ LyricsComponent }

func (LyricsDetails) entity() {}

func (Album) entity() {}

type Result struct {
	Value   Entity
	State   ReadState
	Artwork *ArtworkComponent // optional selected-entity artwork projection
	Updated <-chan struct{}   // ephemeral notification, not snapshot data
}
type Getter interface {
	Get(context.Context, Kind, string, Query) (Result, error)
}
