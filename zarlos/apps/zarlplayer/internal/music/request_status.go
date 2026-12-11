package music

import "time"

// RequestStatus contains only safe request metadata, not provider responses or identifiers.
type RequestStatus struct {
	Operation         string
	HTTPStatus        int
	RetryAt           time.Time
	RetryAfterPresent bool
	LocalCooldown     bool
}
