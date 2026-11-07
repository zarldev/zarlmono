package ui_test

import (
	"context"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/app"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestLyricsFirstUseDoesNotOpenSetting(t *testing.T) {
	d, s := newConsentSessionDriver(t, false)
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	if _, r, w := s.consentSnapshot(); r != 0 || w != 0 {
		t.Fatalf("first use queried preference: reads=%d writes=%d", r, w)
	}
	p := s.Snapshot()
	p.Track.URI = "spotify:track:b"
	s.playing(p)
	d.pulse()
	waitLyricsView(t, d, "first lyric")
	if _, r, w := s.consentSnapshot(); r != 0 || w != 0 || strings.Contains(d.view(), "checking saved preference") {
		t.Fatalf("track change prompted: reads=%d writes=%d", r, w)
	}
}
func TestLyricsLegacySentinelUnavailableWithoutPrompt(t *testing.T) {
	d, s := newConsentSessionDriver(t, false)
	s.load = func(context.Context, string) (music.Lyrics, error) {
		return music.Lyrics{}, app.ErrLyricsFallbackConsentRequired
	}
	d.key("y")
	waitLyricsView(t, d, "lyrics unavailable on Spotify")
	if _, r, w := s.consentSnapshot(); r != 0 || w != 0 || strings.Contains(d.view(), "checking saved preference") {
		t.Fatalf("sentinel prompted: reads=%d writes=%d", r, w)
	}
}
func TestLyricsConsentRevokeAndStaleQuery(t *testing.T) {
	d, s := newConsentSessionDriver(t, true)
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	consentMenu(d)
	old := d.send(keyPress("enter"))
	d.key("esc")
	d.key("esc")
	consentMenu(d)
	next := d.send(keyPress("enter"))
	d.run(old)
	if strings.Contains(d.view(), "LRCLIB fallback enabled") {
		t.Fatal("stale lookup accepted")
	}
	d.run(next)
	d.has("LRCLIB fallback enabled", "Enter toggle")
	d.key("enter")
	if allowed, _, writes := s.consentSnapshot(); allowed || writes != 1 {
		t.Fatalf("revoke allowed=%t writes=%d", allowed, writes)
	}
	d.pulse()
	d.has("LRCLIB disabled")
	d.key("esc")
	consentOpen(t, d)
	d.has("LRCLIB fallback disabled")
	d.key("enter")
	if allowed, _, writes := s.consentSnapshot(); !allowed || writes != 2 {
		t.Fatalf("enable allowed=%t writes=%d", allowed, writes)
	}
}
func TestLyricsConsentSwitchAndLegacyAccountFence(t *testing.T) {
	d, s := newLegacyConsentDriver(t)
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	consentMenu(d)
	stale := d.send(keyPress("enter"))
	p := s.Snapshot()
	p.Account = "other"
	s.playing(p)
	d.pulse()
	d.run(stale)
	if _, reads, writes := s.consentSnapshot(); reads != 0 || writes != 0 {
		t.Fatalf("account switch queried preference: %d/%d", reads, writes)
	}
	p.Account = "account"
	s.playing(p)
	d.pulse()
	d.key("esc")
	consentOpen(t, d)
	cmd := d.send(keyPress("enter"))
	p.Account = "other"
	s.playing(p)
	d.run(cmd)
	if _, _, writes := s.consentSnapshot(); writes != 0 {
		t.Fatal("legacy write crossed account")
	}
}
func TestLyricsConsentUsesExplicitAccount(t *testing.T) {
	d, s := newConsentSessionDriver(t, false)
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	consentOpen(t, d)
	d.key("enter")
	if allowed, _, writes := s.consentSnapshot(); !allowed || writes != 1 {
		t.Fatalf("explicit enable allowed=%t writes=%d", allowed, writes)
	}
}
func TestLyricsConsentExplicitRevokeBoundToAccount(t *testing.T) {
	d, s := newConsentSessionDriver(t, true)
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	consentOpen(t, d)
	d.key("enter")
	if allowed, _, writes := s.consentSnapshot(); allowed || writes != 1 {
		t.Fatalf("explicit revoke allowed=%t writes=%d", allowed, writes)
	}
}
func TestLyricsConsentYOnlyInLyricsView(t *testing.T) {
	d, s := newConsentSessionDriver(t, false)
	consentMenu(d)
	d.has("show lyrics first")
	d.key("enter")
	if strings.Contains(d.view(), "checking saved preference") {
		t.Fatal("source opened without lyrics")
	}
	d.key("esc")
	d.key("y")
	waitLyricsView(t, d, "first lyric")
	d.key("s")
	d.key("Y")
	if _, r, w := s.consentSnapshot(); r != 0 || w != 0 {
		t.Fatalf("editor Y queried preference: %d/%d", r, w)
	}
	d.key("esc")
	d.key("f")
	consentOpen(t, d)
	if _, r, w := s.consentSnapshot(); r != 1 || w != 0 {
		t.Fatalf("artwork source reads=%d writes=%d", r, w)
	}
}
