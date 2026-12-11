package library_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type versionedProvider struct {
	checks  atomic.Int32
	fetches atomic.Int32
}

func (p *versionedProvider) CheckVersion(context.Context, string) (string, error) {
	p.checks.Add(1)
	return "same", nil
}
func (p *versionedProvider) Resolve(context.Context, string) (music.Playlist, error) {
	p.fetches.Add(1)
	return music.Playlist{}, nil
}
func TestUnchangedVersionAvoidsAllItemRequests(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	list := music.Playlist{ID: "id", Name: "cached", Version: "same", FetchedAt: time.Now().Add(-2 * time.Hour), Tracks: []music.Track{{URI: "duplicate"}, {URI: "duplicate"}}}
	if err := s.Put(ctx, "a", list); err != nil {
		t.Fatal(err)
	}
	provider := &versionedProvider{}
	c := library.NewCoordinator(s, provider, "a")
	defer c.Close()
	p, err := c.Open(ctx, "id", true)
	if err != nil {
		t.Fatal(err)
	}
	if provider.checks.Load() != 1 || provider.fetches.Load() != 0 {
		t.Fatalf("checks=%d fullfetches=%d", provider.checks.Load(), provider.fetches.Load())
	}
	if len(p.Tracks) != 2 || !time.Now().Before(p.NextCheck) {
		t.Fatal("unchanged version lost contents or freshness")
	}
	for range 20 {
		if _, err := c.Open(ctx, "id", false); err != nil {
			t.Fatal(err)
		}
	}
	if provider.checks.Load() != 1 || provider.fetches.Load() != 0 {
		t.Fatal("fresh opens revalidated")
	}
}
