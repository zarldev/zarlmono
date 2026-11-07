package ui_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestDisconnectedLyricsFeedbackStaysInFooter(t *testing.T) {
	s := &layoutAudioService{}
	d := newLayoutAudioDriver(t, s)
	d.resize(80, 24)
	d.key("y")
	if len(s.actions) != 0 || len(s.searches) != 0 {
		t.Fatal("offline lyrics toggle scheduled service work")
	}
	rows := strings.Split(d.view(), "\n")
	const feedback = "connect to Spotify for lyrics"
	if !strings.Contains(strings.Join(rows[:len(rows)-1], "\n"), "zarlamp") || !strings.HasSuffix(rows[len(rows)-1], "○") || strings.Contains(rows[0], feedback) {
		t.Fatalf("idle identity/indicator lost: %q", rows)
	}
	if !strings.Contains(rows[len(rows)-1], feedback) || strings.Contains(strings.Join(rows[:len(rows)-1], "\n"), feedback) {
		t.Fatalf("feedback not confined to bottom row: %q", rows)
	}
	s.playback = music.Playback{Ready: true}
	d.pulse()
	if strings.Contains(d.view(), feedback) {
		t.Fatal("connected status retained offline lyrics warning")
	}
	s.playback = music.Playback{}
	d.pulse()
	d.key("s")
	d.key("d")
	d.key("r")
	d.key("a")
	d.key("f")
	d.key("t")
	d.key("y")
	if !strings.Contains(d.view(), "drafty") || len(s.searches) != 0 || len(s.actions) != 0 {
		t.Fatalf("editor draft/action semantics changed: %q", d.view())
	}
	d.key("esc")
	if !strings.Contains(d.view(), feedback) {
		t.Fatal("editor changed lyrics mode")
	}
	s.actionErr = errors.New("action failed")
	d.key("n")
	if !strings.Contains(d.view(), "action failed") || strings.Contains(d.view(), feedback) {
		t.Fatal("command failure did not take priority")
	}
	s2 := &layoutAudioService{problem: &music.Problem{HTTPStatus: 429, Operation: "library"}}
	d2 := newLayoutAudioDriver(t, s2)
	d2.key("y")
	if !strings.Contains(d2.view(), "429") || strings.Contains(d2.view(), feedback) {
		t.Fatalf("request status obscured: %q", d2.view())
	}
}
