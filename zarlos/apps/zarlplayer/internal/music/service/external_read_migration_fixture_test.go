package service_test

import (
	"net/http"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func configureArtworkMigration(t *testing.T, s *service.Service, dir string, transport http.RoundTripper) {
	t.Helper()
	if err := s.ConfigureArtworkWithTransport(music.ArtworkPolicy{}, dir, transport); err != nil {
		t.Fatal(err)
	}
}
