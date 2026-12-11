package ui

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlchat/internal/chat"
)

type videoResult struct {
	generation uint64
	err        error
}

func (m *Model) stopVideo() {
	m.videoGeneration++
	if m.cancelVideo != nil {
		m.cancelVideo()
		m.cancelVideo = nil
	}
	m.videoMessage = ""
}
func (m *Model) playVideo() tea.Cmd {
	if len(m.messages) == 0 || !m.messages[m.selectedMessage].Video {
		return nil
	}
	if m.cancelVideo != nil {
		m.stopVideo()
		m.status = "Video playback cancelled"
		return nil
	}
	backend := m.backend
	m.stopVideo()
	msg := m.messages[m.selectedMessage]
	m.videoMessage = msg.ID
	m.status = "Downloading selected video for local playback · Esc cancels"
	m.statusError = false
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelVideo = cancel
	generation := m.videoGeneration
	player := m.player
	return func() tea.Msg {
		if err := player.Available(); err != nil {
			return videoResult{generation, err}
		}
		result, err := backend.Get(ctx, messageRef(msg, false), chat.MediaQuery{Policy: chat.PreferLocal})
		err = mediaOutcome(result, err)
		if err == nil && ctx.Err() == nil {
			err = player.Play(ctx, []byte(result.Asset.Data))
		}
		return videoResult{generation, err}
	}
}
