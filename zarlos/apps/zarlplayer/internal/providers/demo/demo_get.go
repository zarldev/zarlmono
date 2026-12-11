package demo

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

var demoArtwork struct {
	once sync.Once
	png  []byte
	err  error
}

func fixturePNG() ([]byte, error) {
	demoArtwork.once.Do(func() {
		img := image.NewRGBA(image.Rect(0, 0, 32, 32))
		for y := range 32 {
			for x := range 32 {
				img.Set(x, y, color.RGBA{R: uint8(30 + x*3), G: uint8(45 + y*3), B: 100, A: 255})
			}
		}
		var buf bytes.Buffer
		demoArtwork.err = png.Encode(&buf, img)
		demoArtwork.png = buf.Bytes()
	})
	return demoArtwork.png, demoArtwork.err
}

// Get exposes the offline fixtures through the same entity boundary as live playback.
func (d *Demo) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if err := ctx.Err(); err != nil {
		return music.Result{}, err
	}
	state := music.ReadState{Layer: music.Memory, State: music.Ready, Parts: q.Parts, VerifiedAt: time.Now()}
	switch kind {
	case music.LOGS:
		if _, err := (music.Ref{Kind: kind, ID: id}).Canonical(); err != nil {
			return music.Result{}, err
		}
		if q.Policy > music.Revalidate || q.Parts & ^music.Metadata != 0 || q.Offset != 0 || q.Search != "" {
			return music.Result{}, music.ErrInvalidRef
		}
		state.Layer, state.Parts = music.Local, music.Metadata
		return music.Result{Value: music.LogDetails{Entries: []music.LogEntry{}}, State: state}, nil
	case music.COLLECTION:
		if id == "search" {
			if q.Policy != music.LocalOnly || q.Parts & ^music.Metadata != 0 || q.Offset != 0 || !utf8.ValidString(q.Search) || len(q.Search) > 512 {
				return music.Result{}, music.ErrInvalidRef
			}
			matches := music.CollectionDetails{Tracks: []music.Track{}}
			needle := strings.ToLower(strings.TrimSpace(q.Search))
			for _, p := range d.Fixtures() {
				for _, track := range p.Tracks {
					if err := ctx.Err(); err != nil {
						return music.Result{}, err
					}
					if strings.Contains(strings.ToLower(track.Title+" "+track.Artist+" "+track.Album), needle) {
						matches.Tracks = append(matches.Tracks, track)
					}
				}
			}
			return music.Result{Value: matches, State: state}, nil
		}
		if id != "saved" || q.Search != "" {
			return music.Result{}, music.ErrInvalidRef
		}
		return music.Result{Value: music.CollectionDetails{Playlists: d.Fixtures()}, State: state}, nil
	case music.PLAYLIST, music.ALBUM:
		for _, p := range d.Fixtures() {
			if p.ID == id {
				if kind == music.ALBUM {
					return music.Result{Value: music.Album{ID: p.ID, Name: p.Name, Tracks: p.Tracks, ImageURL: p.ImageURL}, State: state}, nil
				}
				return music.Result{Value: music.PlaylistDetails{Playlist: p}, State: state}, nil
			}
		}
	case music.TRACK, music.LYRICS:
		for _, p := range d.Fixtures() {
			for _, t := range p.Tracks {
				if t.URI == id {
					if kind == music.LYRICS {
						return music.Result{Value: music.LyricsDetails{LyricsComponent: music.LyricsComponent{State: music.Unavailable}}, State: state}, nil
					}
					return music.Result{Value: music.TrackDetails{Track: t, Lyrics: music.LyricsComponent{State: music.Unavailable}}, State: state}, nil
				}
			}
		}
	case music.ARTWORK:
		if id != demoAccount && id != demoCover && id != "demo://fixture" {
			return music.Result{}, music.ErrInvalidRef
		}
		data, err := fixturePNG()
		if err != nil {
			return music.Result{}, err
		}
		return music.Result{Value: music.Artwork{ID: id, PNG: append([]byte(nil), data...), Width: 32, Height: 32}, State: state}, nil
	}
	return music.Result{}, music.ErrInvalidRef
}

// LocalArtwork admits only the demo fixture identifiers; unknown IDs remain subject to the strict URL path.
func (d *Demo) LocalArtwork(ctx context.Context, id string) (music.Artwork, bool, error) {
	if id != demoAccount && id != demoCover && id != "demo://fixture" {
		return music.Artwork{}, false, nil
	}
	if err := ctx.Err(); err != nil {
		return music.Artwork{}, true, err
	}
	data, err := fixturePNG()
	if err != nil {
		return music.Artwork{}, true, err
	}
	return music.Artwork{ID: id, PNG: append([]byte(nil), data...), Width: 32, Height: 32}, true, nil
}

func (d *Demo) PlayEntity(ctx context.Context, kind music.Kind, id string, opts music.PlayOptions) (music.Playback, error) {
	if kind != music.TRACK {
		return music.Playback{}, music.ErrUnsupported
	}
	ref, err := (music.Ref{Kind: kind, ID: id}).Canonical()
	if err != nil {
		return music.Playback{}, err
	}
	refs := opts.Context
	if len(refs) == 0 {
		refs = []music.Ref{ref}
	}
	if opts.Index < 0 || opts.Index >= len(refs) {
		return music.Playback{}, music.ErrInvalidRef
	}
	for i, candidate := range refs {
		canonical, e := candidate.Canonical()
		if e != nil || canonical.Kind != music.TRACK {
			return music.Playback{}, music.ErrInvalidRef
		}
		if i == opts.Index && canonical != ref {
			return music.Playback{}, music.ErrInvalidRef
		}
		if _, e = d.Get(ctx, music.TRACK, canonical.ID, music.Query{Parts: music.Metadata}); e != nil {
			return music.Playback{}, e
		}
	}
	r, err := d.Get(ctx, music.TRACK, ref.ID, music.Query{Parts: music.Metadata})
	if err != nil {
		return music.Playback{}, err
	}
	details, ok := r.Value.(music.TrackDetails)
	if !ok {
		return music.Playback{}, music.ErrInvalidRef
	}
	if err = d.Play(ctx, details.Track); err != nil {
		return music.Playback{}, err
	}
	state := d.Snapshot()
	state.Details = &details
	return state, nil
}
