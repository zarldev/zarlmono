package ui_test

import (
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

func TestHelpSectionsAndPanelHints(t *testing.T) {
	for _, width := range []int{40, 70, 100} {
		d := newDriver(t, &driverService{}, ui.Options{})
		d.resize(width, 30)
		d.key("h")
		for _, heading := range []string{"navigation", "connection", "views · browsing and artwork", "playback · browsing and artwork", "selection · browsing only", "lyrics", "settings / actions · m", "panels and diagnostics"} {
			d.key("home")
			found := false
			for range 60 {
				if strings.Contains(d.view(), heading) {
					found = true
					break
				}
				d.key("down")
			}
			if !found {
				t.Fatalf("width %d missing help section %q: %s", width, heading, d.view())
			}
		}
		d.key("home")
		d.has("Enter/Esc close")
		d.key("esc")
		d.key("s")
		d.has("Esc cancel")
		d.key("esc")
		d.key("m")
		d.has("Esc back")
		d.key("esc")
	}
}
func TestLyricsSettingDismissalNeverChangesPreference(t *testing.T) {
	d, s := newConsentSessionDriver(t, true)
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	consentOpen(t, d)
	d.key("esc")
	d.key("esc")
	if allowed, reads, writes := s.consentSnapshot(); !allowed || reads != 1 || writes != 0 {
		t.Fatalf("dismiss changed preference: %t/%d/%d", allowed, reads, writes)
	}
}
func TestLyricsSettingReturnsToOriginatingView(t *testing.T) {
	for _, origin := range []string{"browse", "art"} {
		for _, closeKey := range []string{"esc", "enter"} {
			t.Run(origin+"/"+closeKey, func(t *testing.T) {
				d, s := newConsentSessionDriver(t, true)
				d.key("y")
				waitLyricsView(t, d, "first lyric")
				if origin == "art" {
					d.key("f")
				}
				consentOpen(t, d)
				d.key(closeKey)
				if closeKey == "enter" {
					if allowed, _, writes := s.consentSnapshot(); allowed || writes != 1 {
						t.Fatalf("toggle: %t/%d", allowed, writes)
					}
				} else {
					if allowed, _, writes := s.consentSnapshot(); !allowed || writes != 0 {
						t.Fatalf("dismiss: %t/%d", allowed, writes)
					}
				}
				d.key("esc") // return from settings menu to originating view
				if origin == "art" {
					if closeKey == "enter" {
						d.has("LRCLIB disabled")
					} else {
						d.has("first lyric")
					}
					d.key("f")
				} else if strings.Contains(d.view(), "settings / actions") {
					t.Fatal("menu remained visible")
				}
			})
		}
	}
}
