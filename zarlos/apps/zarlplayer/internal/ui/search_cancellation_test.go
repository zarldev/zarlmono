package ui_test

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestSearchLeavingPageCancelsEitherPhaseBeforeIO(t *testing.T) {
	for _, key := range []string{"l", "q", "c"} {
		for _, phase := range []string{"local", "catalog"} {
			t.Run(key+"/"+phase, func(t *testing.T) {
				d, s := catalogFixture(t)
				d.key("s")
				d.key("unsaved")
				pending := d.send(tea.KeyPressMsg{Code: uv.KeyEnter})
				if pending == nil {
					t.Fatal("missing local phase")
				}
				wantCalls := 0
				if phase == "catalog" {
					pending = d.send(pending())
					if pending == nil {
						t.Fatal("missing catalog fallback")
					}
					wantCalls = 1 // only the local read has executed
				}
				d.key(key)
				d.run(d.send(pending()))
				if len(searchRequests(s)) != wantCalls || len(s.requests(music.COLLECTION, music.CatalogSearchID)) != 0 {
					t.Fatalf("canceled %s phase issued a read: %+v", phase, searchRequests(s))
				}
			})
		}
	}
}
