package ui_test

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestLyricsModesAndBoundedPanels(t *testing.T) {
	d, s := newConsentSessionDriver(t, true)
	d.key("v")
	consentMenu(d)
	d.has("show lyrics first")
	d.key("esc")
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	for _, origin := range []string{"browse", "art"} {
		if origin == "art" {
			d.key("f")
		}
		d.key("y")
		d.has("first lyric")
		if !strings.Contains(d.view(), "█") {
			t.Fatalf("both mode lacks spectrum: %s", d.view())
		}
		for _, size := range []int{14, 20, 40} {
			d.resize(80, size)
			d.has("first lyric")
		}
		p := s.Snapshot()
		p.Playing = false
		s.playing(p)
		d.pulse()
		d.has("first lyric")
		p.Playing = true
		s.playing(p)
		d.pulse()
		d.key("y") // both → None: no pane and no lyric request
		if strings.Contains(d.view(), "first lyric") {
			t.Fatal("None rendered lyrics")
		}
		before := len(s.requestsSnapshot())
		for range 3 {
			d.pulse()
		}
		if len(s.requestsSnapshot()) != before {
			t.Fatal("None requested lyrics")
		}
		d.key("y") // None → spectrum
		if strings.Contains(d.view(), "first lyric") {
			t.Fatal("spectrum rendered lyrics")
		}
		d.key("y") // spectrum → lyrics; cached document remains available
		d.has("first lyric")
		if origin == "art" {
			d.key("f")
		}
	}
}

func TestLyricsAutoFollowManualScrollAndResume(t *testing.T) {
	d, s := newConsentSessionDriver(t, true)
	d.resize(80, 12)
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	p := s.Snapshot()
	p.PositionMS = 9000
	s.playing(p)
	d.pulse()
	d.has("tenth lyric")
	d.send(tea.KeyPressMsg{Code: uv.KeyPgUp})
	p.PositionMS = 0
	s.playing(p)
	d.pulse()
	if strings.Contains(d.view(), "first lyric") {
		t.Fatalf("manual scroll followed playback: %s", d.view())
	}
	d.send(tea.KeyPressMsg{Code: 'g', Mod: uv.ModCtrl})
	d.has("first lyric")
}
func TestLyricsDelayedHighlight(t *testing.T) {
	d, s := newConsentSessionDriver(t, true)
	d.key("y")
	waitLyricsView(t, d, "second lyric")
	offsetAction(d, 7)
	offsetAction(d, 7)
	if !strings.Contains(offsetMenu(d), "current +200ms") {
		t.Fatal("delay not reflected in presentation")
	}
	p := s.Snapshot()
	if p.PositionMS != 1500 || s.document.Lines[1].StartMS != 1000 {
		t.Fatal("presentation mutated playback or timestamp")
	}
	p.PositionMS = 1200
	s.playing(p)
	d.pulse()
	d.has("second lyric")
}
func TestLyricsPresentationDelayAndIdentity(t *testing.T) {
	d, s := newConsentSessionDriver(t, true)
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	offsetAction(d, 7)
	offsetAction(d, 7)
	if !strings.Contains(offsetMenu(d), "current +200ms") {
		t.Fatal("delay not applied")
	}
	for range 55 {
		offsetAction(d, 7)
	}
	if !strings.Contains(offsetMenu(d), "current +5000ms") {
		t.Fatal("positive clamp")
	}
	for range 110 {
		offsetAction(d, 6)
	}
	if !strings.Contains(offsetMenu(d), "current -5000ms") {
		t.Fatal("negative clamp")
	}
	offsetAction(d, 8)
	if !strings.Contains(offsetMenu(d), "current +0ms") {
		t.Fatal("reset missing")
	}
	p := s.Snapshot()
	p.Track.URI = "spotify:track:b"
	s.playing(p)
	d.pulse()
	if !strings.Contains(offsetMenu(d), "current +0ms") {
		t.Fatal("new track inherited delay")
	}
	p.Account = "another"
	s.playing(p)
	d.pulse()
	if !strings.Contains(offsetMenu(d), "current +0ms") {
		t.Fatal("new account inherited delay")
	}
	d.key("s")
	for _, k := range []string{".", ",", "0"} {
		d.key(k)
	}
	d.has(".,0")
}
func TestLyricsDelayBounded(t *testing.T) {
	d, s := newConsentSessionDriver(t, true)
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	for i := range 65 {
		p := s.Snapshot()
		p.Track.URI = "spotify:track:" + string(rune('A'+i))
		s.playing(p)
		d.pulse()
		waitLyricsView(t, d, "first lyric")
		offsetAction(d, 7)
	}
	if !strings.Contains(offsetMenu(d), "current +100ms") {
		t.Fatal("newest timing lost")
	}
	p := s.Snapshot()
	p.Track.URI = "spotify:track:A"
	s.playing(p)
	d.pulse()
	waitLyricsView(t, d, "first lyric")
	if !strings.Contains(offsetMenu(d), "current +0ms") {
		t.Fatal("oldest timing not evicted")
	}
}
