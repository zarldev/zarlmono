package service

import (
	"context"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

// playbackMetadata is a verified object observation, not playlist membership.
type playbackMetadata struct {
	account string
	track   music.Track
}

func (s *Service) playAndRemember(ctx context.Context, track music.Track) error {
	if err := s.engine.Play(ctx, track); err != nil {
		return err
	}
	s.rememberPlaybackMetadata(s.engine.Snapshot())
	return nil
}

func (s *Service) rememberPlaybackMetadata(state music.Playback) {
	stamp := state.Track.MetadataCheckedAt
	if !state.Ready || state.Account == "" || !strings.HasPrefix(state.Track.URI, "spotify:track:") ||
		len(state.Track.URI) <= len("spotify:track:") || state.Track.ImageURL == "" || stamp.IsZero() ||
		stamp.After(time.Now().Add(time.Minute)) {
		return
	}
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if account == "" || state.Account != account {
		return
	}
	item := playbackMetadata{account: account, track: music.CloneTrack(state.Track)}
	s.savedMu.Lock()
	defer s.savedMu.Unlock()
	if s.savedClosed || s.ctx.Err() != nil {
		return
	}
	if s.playbackMetadata == nil {
		s.playbackMetadata = make(chan playbackMetadata, 1)
		s.savedWG.Add(1)
		go s.runPlaybackMetadata(s.playbackMetadata)
	}
	select {
	case s.playbackMetadata <- item:
	default:
		// The worker may consume the old item between the two selects.
		select {
		case <-s.playbackMetadata:
		default:
		}
		s.playbackMetadata <- item // capacity is now available
	}
}

func (s *Service) persistPlaybackMetadata(ctx context.Context, item playbackMetadata) error {
	s.mu.Lock()
	account := s.account
	s.mu.Unlock()
	if account != item.account || account == "" {
		return nil
	}
	if err := s.store.PutTrackMetadata(ctx, item.account, []music.Track{item.track}, item.track.MetadataCheckedAt); err != nil {
		return err
	}
	// The store may have rejected an older observation. Publish the committed
	// object, never the queue item, and keep its original verification clock.
	cached, err := s.store.GetTrackMetadata(ctx, item.account, []string{item.track.URI})
	if err != nil {
		return err
	}
	if actual, ok := cached[item.track.URI]; ok {
		s.rememberTrackMetadata(item.account, actual.Track)
	}
	return nil
}

func (s *Service) runPlaybackMetadata(queue <-chan playbackMetadata) {
	defer s.savedWG.Done()
	for {
		select {
		case <-s.ctx.Done():
			s.flushPlaybackMetadata(queue, nil)
			return
		default:
		}
		select {
		case <-s.ctx.Done():
			s.flushPlaybackMetadata(queue, nil)
			return
		case item := <-queue:
			ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
			err := s.persistPlaybackMetadata(ctx, item)
			cancel()
			if s.ctx.Err() != nil {
				if err != nil {
					s.flushPlaybackMetadata(queue, &item)
				} else {
					s.flushPlaybackMetadata(queue, nil)
				}
				return
			}
		}
	}
}

// Close cancels normal work; give the latest uncommitted observation one bounded
// local write before the store is closed by its owner.
func (s *Service) flushPlaybackMetadata(queue <-chan playbackMetadata, current *playbackMetadata) {
	select {
	case latest := <-queue:
		current = &latest
	default:
	}
	if current == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 2*time.Second)
	defer cancel()
	_ = s.persistPlaybackMetadata(ctx, *current)
}
