package playback_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	librespot "github.com/devgianlu/go-librespot"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

type codedPageError struct{ code int }

func (e codedPageError) Error() string       { return "typed failure" }
func (e codedPageError) HTTPStatusCode() int { return e.code }

func TestSavedPageErrorStatusAndCause(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  int
	}{
		{&librespot.HTTPStatusError{Endpoint: "collection", StatusCode: 403}, 403},
		{errors.New("invalid status code from collection page: 403"), 403},
		{errors.New("invalid status code from collection: 403"), 403},
		{errors.New("status unavailable at https://host:443/path"), 0},
		{errors.New("invalid status code from collection page: 429"), 429},
		{fmt.Errorf("wrapped: %w", codedPageError{403}), 403},
		{context.DeadlineExceeded, 0},
		{errors.New("request to https://host:443/collection failed"), 0},
		{errors.New("unknown collection page error 403"), 0},
		{errors.New("status code: 999"), 0},
	} {
		f := &savedFake{err: tc.cause}
		_, err := playback.DiscoverSavedPages(t.Context(), f, "user", "artists")
		var page interface{ HTTPStatusCode() int }
		if !errors.As(err, &page) || !errors.Is(err, tc.cause) || page.HTTPStatusCode() != tc.want || !strings.Contains(err.Error(), "saved artists page:") {
			t.Fatalf("cause %q: error=%v status=%d wanted=%d", tc.cause, err, page.HTTPStatusCode(), tc.want)
		}
	}
}
