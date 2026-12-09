package ui_test

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSearchSupersedesCatalogPagingWithoutRestartingIt(t *testing.T) {
	for _, phase := range []string{"editor", "replacement local"} {
		t.Run(phase, func(t *testing.T) {
			d, s := catalogFixture(t)
			s.set(music.COLLECTION, music.CatalogSearchID, music.Result{
				Value: music.CatalogPage{Artists: []music.CatalogItem{{Ref: music.Ref{Kind: music.ARTIST, ID: "spotify:artist:0000000000000000000001"}, Name: "Catalog Singer"}}, NextOffset: 10},
				State: music.ReadState{State: music.Ready, Parts: music.Metadata},
			})
			submitCatalog(d)
			pendingPage := d.send(tea.KeyPressMsg{Text: "j"})
			if pendingPage == nil {
				t.Fatal("near-end browse did not schedule a continuation")
			}
			d.key("s")
			var local tea.Cmd
			if phase == "replacement local" {
				s.set(music.COLLECTION, "search", music.Result{Value: music.CollectionDetails{Tracks: []music.Track{{URI: "cached-replacement", Title: "Replacement Local Hit"}}}, State: music.ReadState{State: music.Ready, Parts: music.Metadata}})
				local = d.send(tea.KeyPressMsg{Code: uv.KeyEnter})
				if local == nil {
					t.Fatal("replacement search skipped its local phase")
				}
				// Browsing the still-visible old results can arm pagination, but
				// it must not take the replacement query's cancellation owner.
				d.key("j")
			}
			remainingPageTick(d)
			d.run(d.send(pendingPage()))
			if calls := s.requests(music.COLLECTION, music.CatalogSearchID); len(calls) != 1 || calls[0].Offset != 0 {
				t.Fatalf("canceled continuation restarted during %s: %+v", phase, calls)
			}
			if local != nil {
				d.run(local)
				d.has("saved search", "Replacement Local Hit")
			} else {
				d.has("search · local first")
			}
			if len(s.requests(music.COLLECTION, music.CatalogSearchID)) != 1 {
				t.Fatal("old pagination canceled the replacement local read")
			}
		})
	}
}
