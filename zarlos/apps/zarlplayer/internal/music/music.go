// Package music defines the player-owned domain and UI service contract.
package music

import (
	"context"
	"time"
)

type Track struct {
	URI               string    `json:"uri"`
	Title             string    `json:"title"`
	Artist            string    `json:"artist"`
	Artists           []Artist  `json:"artists,omitempty"`
	Album             string    `json:"album"`
	AlbumURI          string    `json:"album_uri,omitempty"`
	Label             string    `json:"label,omitempty"`
	Released          string    `json:"released,omitempty"`
	ImageURL          string    `json:"image_url,omitempty"`
	DurationMS        int64     `json:"duration_ms"`
	AddedAt           time.Time `json:"added_at,omitempty"`
	MetadataCheckedAt time.Time `json:"-"`
}

type Playlist struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description,omitempty"`
	Version      string    `json:"version,omitempty"`
	Label        string    `json:"label,omitempty"`
	Released     string    `json:"released,omitempty"`
	ImageURL     string    `json:"image_url,omitempty"`
	Tracks       []Track   `json:"tracks"`
	FetchedAt    time.Time `json:"fetched_at"`
	NextCheck    time.Time `json:"next_check"`
	Cached       bool      `json:"-"`
	Status       string    `json:"-"`
	RefreshError string    `json:"-"`
}

// SavedItem is a native saved collection membership, never inferred from playlists.
type SavedItem struct {
	ID        string    `json:"ID"`
	Name      string    `json:"Name"`
	Artist    string    `json:"Artist"`
	ArtistIDs []string  `json:"ArtistIDs"`
	AddedAt   time.Time `json:"AddedAt"`
	ImageURL  string    `json:"ImageURL"`
	Label     string    `json:"Label"`
	Released  string    `json:"Released"`
}

type Collections struct {
	Artists     []SavedItem
	Albums      []SavedItem
	ArtistState string
	AlbumState  string
}

type Playback struct {
	Track      Track
	Playing    bool
	PositionMS int64
	Volume     int
	Ready      bool
	Account    string
	Error      string
	Queue      []Track
	Spectrum   []float64
	Shuffle    bool
	Repeat     string
	Ended      bool
	Generation uint64
	Details    *TrackDetails
}

type AuthCode struct {
	URL       string
	Code      string
	ExpiresAt time.Time
}

type Action struct {
	Kind  string
	Value int64
	Track Track
}

// Service methods may block; the UI invokes them only through owned commands.
// Snapshot must be concurrency-safe and return copies, not mutable shared slices.
type Service interface {
	Getter
	Player
	Action(context.Context, Action) error
	Snapshot() Playback
	Connect(context.Context, string, func(AuthCode)) error
}

// Player is the typed playback command boundary.
type Player interface {
	PlayEntity(context.Context, Kind, string, PlayOptions) (Playback, error)
}

// EntityPlayer is retained as a compatibility alias.
type EntityPlayer = Player
type PlayOptions struct {
	Context []Ref
	Index   int
}
