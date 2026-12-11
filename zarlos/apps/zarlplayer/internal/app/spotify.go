package app

import (
	"context"
	"fmt"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/lrclib"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/spotify"
)

// SpotifyConfig selects the optional Spotify adapters without starting account access.
type SpotifyConfig struct {
	Reauthorize                         bool
	LibraryClientID, LibraryRedirectURI string
	Artwork                             music.ArtworkPolicy
}

// NewSpotify wires the native engine, optional source and library grant into a service.
// The returned service owns both adapters and closes them in dependency order.
func NewSpotify(ctx context.Context, store *library.Store, dir, account string, cfg SpotifyConfig) (*Service, error) {
	native, err := spotify.NewNative(dir, cfg.Reauthorize)
	if err != nil {
		return nil, err
	}
	s := New(ctx, store, native, dir, account)
	fail := func(err error) (*Service, error) { _ = s.Close(); return nil, err }
	if err := s.ConfigureArtwork(cfg.Artwork, dir); err != nil {
		return fail(err)
	}
	s.EnableDesktopKeyring(keyring.Desktop{})
	s.EnableLyricsFallback(&lrclib.LRCLIB{})
	access, err := spotify.NewLibrary(spotify.LibraryConfig{ClientID: cfg.LibraryClientID, RedirectURI: cfg.LibraryRedirectURI, Profile: dir})
	if err != nil {
		return fail(fmt.Errorf("saved library configuration (--library-client-id / --library-redirect-uri): %w", err))
	}
	if err := s.EnableSavedLibrary(access); err != nil {
		_ = access.Close()
		return fail(err)
	}
	return s, nil
}
