package playback

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"

	librespot "github.com/devgianlu/go-librespot"
)

// savedPageError preserves the native page failure and its HTTP status, if known.
type savedPageError struct {
	kind   string
	cause  error
	status int
}

func (e *savedPageError) Error() string {
	if e.status != 0 {
		return fmt.Sprintf("saved %s page: HTTP %d: %v", e.kind, e.status, e.cause)
	}
	return fmt.Sprintf("saved %s page: %v", e.kind, e.cause)
}
func (e *savedPageError) Unwrap() error       { return e.cause }
func (e *savedPageError) HTTPStatusCode() int { return e.status }

// Prefer the SDK's typed HTTP status; only legacy plain-text failures need parsing.
// Only parse a status following an explicit HTTP/status phrase; never infer it from a URL.
var savedStatusPattern = regexp.MustCompile(`(?i)\b(?:HTTP(?:/[0-9.]+)?|status(?:\s+code)?(?:\s+from\s+[^:\n]+)?)[\s:=]+([1-5][0-9]{2})\b`)

func newSavedPageError(kind string, cause error) error {
	status := 0
	var coded interface{ HTTPStatusCode() int }
	var native *librespot.HTTPStatusError
	if errors.As(cause, &native) {
		status = native.StatusCode
	} else if errors.As(cause, &coded) {
		status = coded.HTTPStatusCode()
	} else if match := savedStatusPattern.FindStringSubmatch(cause.Error()); len(match) == 2 {
		status, _ = strconv.Atoi(match[1])
	}
	if status < 100 || status > 599 {
		status = 0
	}
	return &savedPageError{kind: kind, cause: cause, status: status}
}
