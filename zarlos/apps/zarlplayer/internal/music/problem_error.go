package music

import (
	"errors"
	"fmt"
)

// ProblemError carries a controlled retrieval failure without exposing provider data.
type ProblemError struct{ Problem Problem }

func (e ProblemError) Error() string {
	if e.Problem.HTTPStatus != 0 {
		return fmt.Sprintf("HTTP %d", e.Problem.HTTPStatus)
	}
	if e.Problem.Status != "" {
		return e.Problem.Status
	}
	return "unavailable"
}

func (e ProblemError) HTTPStatusCode() int { return e.Problem.HTTPStatus }

var (
	ErrLibraryAuthorizationRequired = errors.New("library authorization required")
	ErrLibraryAuthorizationConfig   = errors.New("library authorization configuration invalid")
	ErrLibraryAccountMismatch       = errors.New("library authorization account mismatch")
	ErrLibraryKeyringUnavailable    = errors.New("library authorization keyring unavailable")
	ErrLibraryAuthorizationDenied   = errors.New("spotify authorization was denied")
	ErrLibraryAuthorizationFailed   = errors.New("spotify authorization failed")
)
