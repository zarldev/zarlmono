package service

import "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"

// identify delegates opaque references to the selected provider. Legacy engines
// retain the exact Spotify canonicalization contract.
func (s *Service) identify(kind music.Kind, id string) (music.Ref, error) {
	if adapter, ok := s.engine.(interface {
		Identify(music.Kind, string) (music.Ref, error)
	}); ok {
		ref, err := adapter.Identify(kind, id)
		if err != nil {
			return music.Ref{}, err
		}
		if ref.Kind != kind {
			return music.Ref{}, music.ErrInvalidRef
		}
		return ref.Canonical()
	}
	return (music.Ref{Kind: kind, ID: id}).Canonical()
}

// ProviderID selects namespaced source and cooldown identities. Legacy engines
// retain the existing Spotify keys and persisted lyric source names.
func (s *Service) providerID() string {
	if adapter, ok := s.engine.(interface{ ProviderID() string }); ok {
		if id := adapter.ProviderID(); id != "" {
			return id
		}
	}
	return sourceSpotify
}
func (s *Service) libraryNamespace() string { return s.providerID() + "-library" }
func (s *Service) validTrack(id string) bool {
	ref, err := s.identify(music.TRACK, id)
	return err == nil && ref.ID == id
}
