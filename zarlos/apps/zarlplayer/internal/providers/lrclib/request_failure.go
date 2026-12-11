package lrclib

import (
	"context"
	"errors"
)

// Keep only a safe timeout classification, never the underlying URL, query,
// DNS/transport error, or response body. Timeout follows the standard net.Error
// capability, so the music service need not import this provider.
type requestFailureError struct{ timedOut bool }

func (e requestFailureError) Error() string { return "LRCLIB request failed" }
func (e requestFailureError) Timeout() bool { return e.timedOut }

func safeRequestFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var timeout interface{ Timeout() bool }
	return requestFailureError{timedOut: errors.As(err, &timeout) && timeout.Timeout()}
}
