package service_test

import (
	"context"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// diagnosticParityEngine supplies the public track metadata port and a safe provider label.
type diagnosticParityEngine struct{ *fixtureEngine }

func (*diagnosticParityEngine) ProviderID() string { return "alternative" }

func (*diagnosticParityEngine) FetchTrackMetadata(context.Context, []string) ([]music.Track, error) {
	return nil, &music.ProviderHTTPError{Status: 503}
}

type diagnosticParityLibrary struct{ fail bool }

func (*diagnosticParityLibrary) DiscoverSaved(context.Context, string, string) ([]music.SavedItem, error) {
	return nil, nil
}

func (p *diagnosticParityLibrary) DiscoverArtistAlbumPage(_ context.Context, _ string, artist string, offset int) (music.AlbumPage, error) {
	if p.fail {
		return music.AlbumPage{}, &music.ProviderHTTPError{Status: 503}
	}
	return music.AlbumPage{ArtistURI: artist, Scope: artistReleasesScope, Offset: offset, NextOffset: offset + 10}, nil
}

func (*diagnosticParityLibrary) Close() error { return nil }
