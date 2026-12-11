package app

import (
	"context"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// NewOffline wires the fixture provider and its initial durable library state.
func NewOffline(ctx context.Context, store *library.Store, dir string, policy music.ArtworkPolicy) (*Service, error) {
	fixture := NewDemo()
	for _, list := range fixture.Fixtures() {
		if err := store.Put(ctx, "demo", list); err != nil {
			return nil, err
		}
	}
	s := New(ctx, store, fixture, dir, "demo")
	if err := s.ConfigureArtwork(policy, dir); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}
