// Package spotify owns the native Spotify engine and optional library grant.
package spotify

import (
	"path/filepath"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

// Native composes Spotify playback; all native session and credential behavior stays below this boundary.
type Native struct{ *playback.Engine }

func NewNative(dir string, reauthorize bool) (*Native, error) {
	engine := playback.New(filepath.Join(dir, "credentials"))
	if err := engine.EnableCredentialKeyring(keyring.Desktop{}, dir); err != nil {
		_ = engine.Close()
		return nil, err
	}
	if reauthorize {
		engine.ForceAuthorization()
	}
	return &Native{Engine: engine}, nil
}

func (n *Native) ProviderID() string { return "spotify" }

type LibraryConfig struct{ ClientID, RedirectURI, Profile string }

func NewLibrary(cfg LibraryConfig) (*libraryauth.Client, error) {
	return libraryauth.New(libraryauth.Config{ClientID: cfg.ClientID, RedirectURI: cfg.RedirectURI, Profile: cfg.Profile, Store: keyring.Desktop{}})
}
