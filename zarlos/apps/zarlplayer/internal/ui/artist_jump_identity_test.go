package ui_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

func TestArtistJumpDoesNotBypassProviderIdentityCheck(t *testing.T) {
	s := &artistNavigationService{failures: map[music.Kind]error{music.TRACK: errors.New("identity rejected; private=must-not-appear")}}
	d := artistQueueDriver(t, s)
	d.key("a")
	d.has("credited artists unavailable")
	if strings.Contains(d.view(), "must-not-appear") || s.readCount(music.TRACK, externalTrackOne) != 1 || s.readCount(music.ARTIST, "") != 0 || s.plays != 0 {
		t.Fatal("cached credit bypassed rejected account check")
	}
}
