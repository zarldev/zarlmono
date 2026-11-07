package service

import (
	"context"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// rememberPlaybackSelection is called under commands after playback and index commit.
// A failed local write must never turn a successful audio command into a failure.
func (s *Service) rememberPlaybackSelection() {
	state := s.engine.Snapshot()
	s.mu.Lock()
	account := s.account
	index := s.index
	tracks := music.CloneTracks(s.tracks)
	s.mu.Unlock()
	if account == "" || state.Account != account || state.Track.URI == "" {
		return
	}
	if index < 0 || index >= len(tracks) || tracks[index].URI != state.Track.URI {
		tracks = []music.Track{music.CloneTrack(state.Track)}
		index = 0
	}
	selection := music.PlaybackSelection{TrackURI: state.Track.URI, ContextName: "last played", Tracks: tracks, Index: index, PlayedAt: time.Now().UTC()}
	// This local, bounded write survives cancellation of the initiating audio command.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 2*time.Second)
	defer cancel()
	if err := s.store.PutPlaybackSelection(ctx, account, selection); err != nil {
		s.appendDiagnostic(music.LogEntry{Level: levelWarning, Component: componentLocal, Operation: "save last selection", Message: "last selection could not be saved"}, "")
	}
}

func (s *Service) getPlaybackSelection(ctx context.Context, account string) (music.Result, error) {
	result := music.Result{Value: music.PlaybackSelection{Index: -1}, State: music.ReadState{Layer: music.Local, State: music.Unavailable, Parts: music.Metadata}}
	if account == "" {
		return result, nil
	}
	selection, found, err := s.store.GetPlaybackSelection(ctx, account)
	if err != nil {
		return music.Result{}, err
	}
	if found {
		result.Value = selection
		result.State.State = music.Ready
		result.State.VerifiedAt = selection.PlayedAt
	}
	return result, nil
}
