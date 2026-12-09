package ui_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/ui"
)

// Media completion can schedule additional visible previews/avatars. Drive the
// public command batches to quiescence, without starting the recurring UI tick.
func runMediaCommands(t *testing.T, m *ui.Model, command tea.Cmd) {
	t.Helper()
	pending := []tea.Cmd{command}
	for steps := 0; len(pending) > 0; steps++ {
		if steps >= 128 {
			t.Fatal("media commands did not quiesce")
		}
		current := pending[0]
		pending = pending[1:]
		if current == nil {
			continue
		}
		message := current()
		if batch, ok := message.(tea.BatchMsg); ok {
			pending = append(pending, batch...)
		} else if _, next := m.Update(message); next != nil {
			pending = append(pending, next)
		}
	}
}

func TestViewerClickClosesNormalNarrowAndFullscreenWithoutClickThrough(t *testing.T) {
	for _, mode := range []struct {
		width      int
		fullscreen bool
	}{{100, false}, {44, false}, {100, true}} {
		m, _ := inlinePhoto(t, mode.width)
		x, y := visibleImageCell(t, m, mode.width)
		_, open := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if open == nil {
			t.Fatal("photo opening command missing")
		}
		m.Update(open())
		if mode.fullscreen {
			key(m, 'f', "f")
		}
		y = paneHeading(t, m, "messages") + 1
		x = mode.width - 2
		before := plain(m)
		m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
		m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
		if plain(m) != before {
			t.Fatal("right click or release dismissed the viewer")
		}
		m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if strings.Contains(plain(m), "640 × 400") || !strings.Contains(plain(m), "The same photo, shared again") {
			t.Fatalf("viewer click did not return to history at %+v", mode)
		}
		// The close event must not activate the inline attachment underneath.
		if strings.Contains(plain(m), "Loading photo") {
			t.Fatal("viewer close clicked through and reopened a photo")
		}
	}
}

func TestViewerClickCancelsLoadingAndFencesLateResults(t *testing.T) {
	for _, completed := range []bool{false, true} {
		m, _ := inlinePhoto(t, 100)
		x, y := visibleImageCell(t, m, 100)
		_, open := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if open == nil {
			t.Fatal("photo command missing")
		}
		var result tea.Msg
		if completed {
			result = open()
		}
		click(m, 80, paneHeading(t, m, "messages")+1, tea.MouseLeft)
		if !completed {
			result = open()
		}
		m.Update(result)
		if strings.Contains(plain(m), "640 × 400") || strings.Contains(plain(m), "Loading photo") {
			t.Fatal("late/cancelled image result reopened a mouse-closed viewer")
		}
	}
}

type videoClickSource struct {
	*chat.Demo
	requested chat.MediaRef
}

func (s *videoClickSource) Get(ctx context.Context, ref chat.MediaRef, query chat.MediaQuery) (chat.MediaResult, error) {
	if err := ctx.Err(); err != nil {
		return chat.MediaResult{}, err
	}
	if ref.Kind == chat.Video {
		s.requested = ref
		// The owned player helper ignores codec bytes. This fixture tests the
		// UI-to-player handoff, not codec decoding or audio hardware.
		return chat.MediaResult{Asset: chat.Asset{Kind: chat.Video, Data: "offline-video-fixture"}, State: chat.MediaState{Status: "ready"}}, nil
	}
	return s.Demo.Get(ctx, ref, query)
}

func videoClickModel(t *testing.T, width int) (*ui.Model, *videoClickSource, string) {
	t.Helper()
	dir := t.TempDir()
	marker := filepath.Join(dir, "played")
	t.Setenv("ZARLCHAT_VIDEO_CLICK_MARKER", marker)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "mpv"), []byte("#!/bin/sh\nprintf played > \"$ZARLCHAT_VIDEO_CLICK_MARKER\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	source := &videoClickSource{Demo: chat.NewDemo()}
	m := ui.New(t.Context(), source, ui.Options{Demo: true, NoImages: true})
	m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	key(m, 'j', "j")
	key(m, tea.KeyTab, "")
	return m, source, marker
}

func TestVideoClickStartsOwnedPlaybackFromThumbnailAndPlayLabel(t *testing.T) {
	for _, hit := range []string{"thumbnail", "play-label"} {
		for _, width := range []int{100, 44} {
			m, source, marker := videoClickModel(t, width)
			x, y := visibleImageCell(t, m, width)
			if hit == "play-label" {
				for row, text := range strings.Split(plain(m), "\n") {
					if strings.Contains(text, "▶ video") {
						y = row
						break
					}
				}
			}
			_, play := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			if play == nil || !strings.Contains(plain(m), "Downloading selected video") {
				t.Fatal("video click did not schedule playback")
			}
			runMediaCommands(t, m, play) // Play waits and reaps the helper before returning.
			if source.requested.Kind != chat.Video || source.requested.MessageID != "7" || !strings.Contains(plain(m), "Video playback finished") {
				t.Fatalf("video click did not fetch/play selected video: hit=%s width=%d ref=%+v view=%q", hit, width, source.requested, plain(m))
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatal("owned player helper did not run", err)
			}
		}
	}
}

func TestVideoClickCaptionPaddingAndButtonsDoNotActivateAndEscapeCancels(t *testing.T) {
	m, source, marker := videoClickModel(t, 100)
	x, y := visibleImageCell(t, m, 100)
	captionY := y
	for row, text := range strings.Split(plain(m), "\n") {
		if strings.Contains(text, "Sunday by the water") {
			captionY = row
		}
	}
	for _, event := range []tea.MouseClickMsg{{X: x, Y: captionY, Button: tea.MouseLeft}, {X: 99, Y: y, Button: tea.MouseLeft}, {X: x, Y: y, Button: tea.MouseRight}} {
		_, command := m.Update(event)
		if command != nil || strings.Contains(plain(m), "Downloading selected video") {
			t.Fatal("non-video target scheduled playback")
		}
	}
	_, play := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if play == nil {
		t.Fatal("video command missing")
	}
	key(m, tea.KeyEscape, "")
	m.Update(play())
	if source.requested.Kind == chat.Video || !strings.Contains(plain(m), "Video playback cancelled") {
		t.Fatal("cancelled click request fetched video or overwrote cancellation")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled video command launched a player", err)
	}
}
