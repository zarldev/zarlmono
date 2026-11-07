package lrclib_test

import (
	"errors"
	"io"
	"net/http"
	"testing"
)

type privateTimeoutError struct{}

func (privateTimeoutError) Error() string { return "https://private.invalid/?token=must-not-appear" }
func (privateTimeoutError) Timeout() bool { return true }

type timeoutBody struct{}

func (timeoutBody) Read([]byte) (int, error) { return 0, privateTimeoutError{} }
func (timeoutBody) Close() error             { return nil }

func TestWireTimeoutClassificationIsPreservedWithoutPrivateDetails(t *testing.T) {
	for _, bodyFailure := range []bool{false, true} {
		c := client(func(*http.Request) (*http.Response, error) {
			if !bodyFailure {
				return nil, privateTimeoutError{}
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: timeoutBody{}}, nil
		})
		_, err := c.Lyrics(t.Context(), fixture())
		var timed interface{ Timeout() bool }
		if err == nil || err.Error() != "LRCLIB request failed" || !errors.As(err, &timed) || !timed.Timeout() {
			t.Fatalf("wire timeout lost safe classification: %v", err)
		}
	}
	c := client(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(errorReader{})}, nil
	})
	_, err := c.Lyrics(t.Context(), fixture())
	var timed interface{ Timeout() bool }
	if err == nil || !errors.As(err, &timed) || timed.Timeout() {
		t.Fatal("ordinary response read failure was mislabeled as timeout")
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("private transport error") }
