package ui_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/ui"
)

// consentModesService supplies both the actual lyric resource and an account-local preference.
type consentModesService struct {
	lyricsPlaybackService
	consentMu       sync.Mutex
	allowed         bool
	reads, writes   int
	explicitAccount string
	explicitWrites  int
	available       bool
}

func (s *consentModesService) LyricsFallbackAvailable() bool { return s.available }
func (s *consentModesService) LyricsFallbackConsent(context.Context) (bool, error) {
	s.consentMu.Lock()
	defer s.consentMu.Unlock()
	s.reads++
	return s.allowed, nil
}
func (s *consentModesService) SetLyricsFallbackConsent(_ context.Context, allow bool) error {
	s.consentMu.Lock()
	defer s.consentMu.Unlock()
	s.writes++
	s.allowed = allow
	return nil
}
func (s *consentModesService) consentSnapshot() (bool, int, int) {
	s.consentMu.Lock()
	defer s.consentMu.Unlock()
	return s.allowed, s.reads, s.writes
}

// legacyConsentService deliberately lacks the explicit account writer, exercising
// the Snapshot fence in the public menu command.
type legacyConsentService struct {
	lyricsPlaybackService
	pref *consentModesService
}

func (s *legacyConsentService) LyricsFallbackAvailable() bool {
	return s.pref.LyricsFallbackAvailable()
}
func (s *legacyConsentService) LyricsFallbackConsent(ctx context.Context) (bool, error) {
	return s.pref.LyricsFallbackConsent(ctx)
}
func (s *legacyConsentService) SetLyricsFallbackConsent(ctx context.Context, allow bool) error {
	return s.pref.SetLyricsFallbackConsent(ctx, allow)
}
func (s *legacyConsentService) consentSnapshot() (bool, int, int) { return s.pref.consentSnapshot() }
func newLegacyConsentDriver(t *testing.T) (*driver, *legacyConsentService) {
	t.Helper()
	pref := &consentModesService{available: true}
	legacy := &legacyConsentService{pref: pref}
	legacy.playing(music.Playback{Ready: true, Playing: true, Account: "account", Track: music.Track{URI: "spotify:track:a"}})
	legacy.document = music.Lyrics{Lines: []music.LyricLine{{Text: "first lyric"}}}
	d := menuSessionDriver(t, legacy, ui.Options{DataDir: t.TempDir()})
	d.resize(80, 30)
	return d, legacy
}
func (s *consentModesService) SetLyricsFallbackConsentForAccount(_ context.Context, account string, allow bool) error {
	s.consentMu.Lock()
	defer s.consentMu.Unlock()
	s.explicitAccount = account
	s.explicitWrites++
	s.writes++
	s.allowed = allow
	return nil
}

// newConsentSessionDriver passes the consent-capable provider itself, not its embedded loader.
func newConsentSessionDriver(t *testing.T, allowed bool) (*driver, *consentModesService) {
	t.Helper()
	s := &consentModesService{available: true, allowed: allowed}
	s.playing(music.Playback{Ready: true, Playing: true, Account: "account", Track: music.Track{URI: "spotify:track:a"}, PositionMS: 1500})
	s.document = music.Lyrics{Synced: true, Provider: "LRCLIB", Source: "lrclib", Lines: []music.LyricLine{{StartMS: 0, Text: "first lyric"}, {StartMS: 1000, Text: "second lyric"}, {StartMS: 2000, Text: "third lyric"}, {StartMS: 3000, Text: "fourth lyric"}, {StartMS: 4000, Text: "fifth lyric"}, {StartMS: 5000, Text: "sixth lyric"}, {StartMS: 6000, Text: "seventh lyric"}, {StartMS: 7000, Text: "eighth lyric"}, {StartMS: 8000, Text: "ninth lyric"}, {StartMS: 9000, Text: "tenth lyric"}}}
	d := menuSessionDriver(t, s, ui.Options{DataDir: t.TempDir()})
	d.resize(80, 30)
	return d, s
}
func consentMenu(d *driver) {
	d.key("m")
	d.key("home")
	for range 5 {
		d.key("down")
	}
}
func consentOpen(t *testing.T, d *driver) {
	t.Helper()
	consentMenu(d)
	if !strings.Contains(d.view(), "Lyrics source") {
		t.Fatalf("source entry missing: %s", d.view())
	}
	cmd := d.send(keyPress("enter"))
	if cmd == nil || !strings.Contains(d.view(), "checking saved preference") {
		t.Fatalf("no pending disclosure: %s", d.view())
	}
	if premature := d.send(keyPress("enter")); premature != nil {
		t.Fatal("pending Enter wrote preference")
	}
	d.run(cmd)
	if !strings.Contains(d.view(), "LRCLIB fallback") {
		t.Fatalf("preference unavailable: %s", d.view())
	}
}
