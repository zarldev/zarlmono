package service

import "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"

// PlayingContext is a local snapshot for jump-to-current; it performs no library
// refresh or playback command. Explicit queued additions get their own view.
func (s *Service) PlayingContext() ([]music.Track, int) {
	state := s.engine.Snapshot()
	if state.Track.URI == "" {
		return nil, -1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index >= 0 && s.index < len(s.tracks) && s.tracks[s.index].URI == state.Track.URI {
		return music.CloneTracks(s.tracks), s.index
	}
	return []music.Track{music.CloneTrack(state.Track)}, 0
}
