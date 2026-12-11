package ui_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

type catalogPagingService struct {
	retrievalUIService
	offsets []int
	fail    bool
}

func (s *catalogPagingService) Get(ctx context.Context, kind music.Kind, id string, q music.Query) (music.Result, error) {
	if kind == music.COLLECTION && id == "search" {
		return music.Result{Value: music.CollectionDetails{}, State: music.ReadState{State: music.Ready, Parts: music.Metadata}}, nil
	}
	if kind != music.COLLECTION || id != music.CatalogSearchID {
		return s.retrievalUIService.Get(ctx, kind, id, q)
	}
	s.offsets = append(s.offsets, q.Offset)
	if s.fail && q.Offset > 0 {
		return music.Result{}, errors.New("catalog page unavailable")
	}
	p := music.CatalogPage{Offset: q.Offset, Complete: true, NextOffset: -1}
	if q.Offset == 0 {
		p.Complete = false
		p.NextOffset = 10
		for i := range 10 {
			p.Artists = append(p.Artists, music.CatalogItem{Ref: music.Ref{Kind: music.ARTIST, ID: fmt.Sprintf("spotify:artist:%022d", i)}, Name: fmt.Sprintf("Singer %d", i)})
		}
	} else {
		p.Artists = []music.CatalogItem{{Name: "Singer next"}}
	}
	return music.Result{Value: p}, nil
}

func TestCatalogSearchExplicitPagingAndErrorRetention(t *testing.T) {
	s := &catalogPagingService{}
	d := retrievalSession(t, s)
	submitCatalog(d)
	if len(s.offsets) != 1 || s.offsets[0] != 0 {
		t.Fatalf("initial offsets: %v", s.offsets)
	}
	for range 6 {
		d.key("j")
	}
	if len(s.offsets) != 1 {
		t.Fatalf("paged before near end: %v", s.offsets)
	}
	s.fail = true
	d.key("j")
	if len(s.offsets) != 2 || s.offsets[1] != 10 {
		t.Fatalf("near-end page: %v", s.offsets)
	}
	d.has("Singer 7")
	d.pulse()
	if len(s.offsets) != 2 {
		t.Fatalf("automatic retry: %v", s.offsets)
	}
	s.fail = false
	d.key("j")
	d.has("Singer next")
	if len(s.offsets) != 3 {
		t.Fatalf("explicit retry: %v", s.offsets)
	}
	d.pulse()
	if len(s.offsets) != 3 {
		t.Fatalf("repeated completed page: %v", s.offsets)
	}
}

func TestCatalogSearchStaleBackAndAccount(t *testing.T) {
	d, s := catalogFixture(t)
	d.key("/")
	d.key("z")
	pending := d.send(tea.KeyPressMsg{Code: uv.KeyEnter})
	if pending == nil {
		t.Fatal("missing search command")
	}
	// Preserve coverage of cancellation of the provider command itself, now
	// scheduled only after the local cache has honestly reported no matches.
	provider := d.send(pending())
	if provider == nil {
		t.Fatal("missing catalog fallback command")
	}
	d.key("backspace")
	d.send(provider())
	if len(s.requests(music.COLLECTION, music.CatalogSearchID)) != 0 {
		t.Fatal("canceled search issued a request")
	}
	d.has("playlists")
	submitCatalog(d)
	s.playback.Account = "other"
	d.pulse()
	d.has("playlists")
}
