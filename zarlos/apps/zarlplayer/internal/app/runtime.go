package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/gofrs/flock"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/mpris"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/providers/spotify"
)

// Config describes the resources needed by one player instance.
type Config struct {
	Demo                                bool
	DataDir                             string
	Reauthorize                         bool
	NoMPRIS                             bool
	LibraryClientID, LibraryRedirectURI string
	Artwork                             music.ArtworkPolicy
}

// Runtime owns the profile resources, service and optional desktop controls.
type Runtime struct {
	Service   *Service
	DataDir   string
	Warnings  []string
	store     *library.Store
	lock      *flock.Flock
	tempDir   string
	media     interface{ Close() error }
	cancel    context.CancelFunc
	closeOnce sync.Once
	closeErr  error
}

// Build validates configuration before touching the profile, then owns all allocated resources.
func Build(ctx context.Context, cfg Config) (*Runtime, error) {
	if _, err := music.ValidateArtworkPolicy(cfg.Artwork); err != nil {
		return nil, err
	}
	if !cfg.Demo {
		candidate, err := spotify.NewLibrary(spotify.LibraryConfig{ClientID: cfg.LibraryClientID, RedirectURI: cfg.LibraryRedirectURI, Profile: "validation-only"})
		if err != nil {
			return nil, fmt.Errorf("saved library configuration (--library-client-id / --library-redirect-uri): %w", err)
		}
		if err := candidate.Close(); err != nil {
			return nil, err
		}
	}
	ownedCtx, cancel := context.WithCancel(ctx)
	r := &Runtime{cancel: cancel}
	if err := acquireRuntime(ownedCtx, cfg, r); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

// acquireRuntime adds each resource to its owner before acquiring its dependents.
func acquireRuntime(ctx context.Context, cfg Config, r *Runtime) error {
	var err error
	dir := cfg.DataDir
	if dir == "" {
		if cfg.Demo {
			dir, err = os.MkdirTemp("", "zarlplayer-demo-*")
			if err != nil {
				return err
			}
			r.tempDir = dir
		} else {
			base := os.Getenv("XDG_DATA_HOME")
			if base == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				base = filepath.Join(home, ".local", "share")
			}
			dir = filepath.Join(base, "zarlplayer")
		}
	}
	r.DataDir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.DataDir, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(r.DataDir, "player.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errors.New("another player instance owns this data directory")
	}
	r.lock = lock
	if err := os.Chmod(filepath.Join(r.DataDir, "player.lock"), 0600); err != nil {
		return err
	}
	r.store, err = library.Open(filepath.Join(r.DataDir, "library.sqlite"))
	if err != nil {
		return err
	}
	if cfg.Demo {
		r.Service, err = NewOffline(ctx, r.store, r.DataDir, cfg.Artwork)
	} else {
		r.Service, err = NewSpotify(ctx, r.store, r.DataDir, LastAccount(r.DataDir), SpotifyConfig{Reauthorize: cfg.Reauthorize, LibraryClientID: cfg.LibraryClientID, LibraryRedirectURI: cfg.LibraryRedirectURI, Artwork: cfg.Artwork})
	}
	if err != nil {
		return err
	}
	if !cfg.Demo && !cfg.NoMPRIS {
		r.media, err = mpris.Start(ctx, r.Service)
		if err != nil {
			r.Warnings = append(r.Warnings, "OS media controls unavailable")
		}
	}
	return nil
}

// Close cancels work and releases resources in reverse acquisition order.
func (r *Runtime) Close() error {
	if r == nil {
		return nil
	}
	r.closeOnce.Do(func() {
		if r.cancel != nil {
			r.cancel()
		}
		if r.media != nil {
			r.closeErr = errors.Join(r.closeErr, r.media.Close())
		}
		if r.Service != nil {
			r.closeErr = errors.Join(r.closeErr, r.Service.Close())
		}
		if r.store != nil {
			r.closeErr = errors.Join(r.closeErr, r.store.Close())
		}
		if r.lock != nil {
			r.closeErr = errors.Join(r.closeErr, r.lock.Close())
		}
		if r.tempDir != "" {
			r.closeErr = errors.Join(r.closeErr, os.RemoveAll(r.tempDir))
		}
	})
	return r.closeErr
}
