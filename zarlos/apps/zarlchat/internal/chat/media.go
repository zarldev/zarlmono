package chat

import (
	"context"
	"image"
	"strings"
	"time"
)

// MediaKind selects the resource, not a provider transport or URL.
type MediaKind string

const (
	Photo  MediaKind = "photo"
	Video  MediaKind = "video"
	Poster MediaKind = "poster"
	Avatar MediaKind = "avatar"
)

// MediaRef identifies an account-local message attachment or a person/chat image.
// ChatID on an Avatar supplies shared-group context, not a different identity.
type MediaRef struct {
	Kind                        MediaKind
	ChatID, MessageID, PersonID string
}

// Key is an opaque cache identity. The store additionally scopes it by account.
func (r MediaRef) Key() string {
	if r.Kind == Avatar {
		return string(r.Kind) + "\x00" + r.PersonID
	}
	return strings.Join([]string{string(r.Kind), r.ChatID, r.MessageID}, "\x00")
}

// MediaPolicy controls provider admission through the single Get boundary.
type MediaPolicy uint8

const (
	PreferLocal MediaPolicy = iota
	LocalOnly
	Revalidate
)

// MediaQuery changes read policy without changing resource identity.
type MediaQuery struct{ Policy MediaPolicy }

// Asset carries validated native bytes and a small read-only fallback image.
// Data is immutable PNG for pictures and original bytes for video. Full photos
// are never reduced to the embedded WhatsApp thumbnail for native rendering.
type Asset struct {
	Kind          MediaKind
	Data          string
	Width, Height int
	Fallback      image.Image
}

// MediaError contains only sanitized diagnostics, never URLs or media keys.
type MediaError struct {
	Code, Message string
	HTTPStatus    int
	RetryAt       time.Time
}

func (p MediaError) Error() string { return p.Message }

// MediaState reports actual cache provenance, coverage and refresh outcome.
type MediaState struct {
	Layer, Status        string
	CheckedAt, NextCheck time.Time
	Problem              MediaError
}

// MediaResult can retain a usable cached asset alongside a refresh problem.
type MediaResult struct {
	Asset Asset
	State MediaState
}

// HasAsset distinguishes a usable picture/video from a negative cache record.
func (r MediaResult) HasAsset() bool { return len(r.Asset.Data) > 0 }

// MediaReader is the single retrieval entry point used for all UI media.
type MediaReader interface {
	Get(context.Context, MediaRef, MediaQuery) (MediaResult, error)
}

// RawMedia is provider input to the asset boundary, never exposed to the UI.
type RawMedia struct {
	Kind MediaKind
	Data []byte
}
