package service

import (
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/operations"
)

// RetrievalTimeoutError is a local operation deadline, not a provider HTTP failure.
type RetrievalTimeoutError struct{ RetryAt time.Time }

func (e *RetrievalTimeoutError) Error() string { return retrievalTimeoutMessage }
func (e *RetrievalTimeoutError) Unwrap() error { return operations.ErrBudgetExceeded }

const retrievalBackoff = time.Minute

func keyAccount(key string) string {
	for i := range key {
		if key[i] == '|' {
			return key[:i]
		}
	}
	return ""
}
