package music

import "errors"

// Artwork is an immutable raw PNG asset; callers must not modify PNG.
type Artwork struct {
	ID            string
	PNG           []byte
	Width, Height int
	// FallbackRows is the prepared, five-row, ten-column truecolor half-block preview.
	FallbackRows    []string
	PreparedVersion int
}

// Clone detaches mutable asset storage from the cached original.
func (a Artwork) Clone() Artwork {
	a.PNG = append([]byte(nil), a.PNG...)
	a.FallbackRows = append([]string(nil), a.FallbackRows...)
	return a
}

func (Artwork) entity() {}

type ArtworkPolicy struct {
	MaxBytes   int64
	MaxEntries int
}

var DefaultArtworkPolicy = ArtworkPolicy{MaxBytes: 1024 << 20, MaxEntries: 8192}

func ValidateArtworkPolicy(p ArtworkPolicy) (ArtworkPolicy, error) {
	if p.MaxBytes == 0 {
		p.MaxBytes = DefaultArtworkPolicy.MaxBytes
	}
	if p.MaxEntries == 0 {
		p.MaxEntries = DefaultArtworkPolicy.MaxEntries
	}
	if p.MaxBytes < 16<<20 || p.MaxBytes > 8192<<20 || p.MaxEntries < 1 || p.MaxEntries > 65536 {
		return ArtworkPolicy{}, errors.New("artwork cache limits must be 16..8192 MiB and 1..65536 entries")
	}
	return p, nil
}
