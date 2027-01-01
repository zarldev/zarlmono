//go:build !unix && !windows

package extensions

import (
	"fmt"
	"os"
)

func openChild(_ *os.File, _ string, _ os.FileMode) (*os.File, error) {
	return nil, fmt.Errorf("%w: no no-follow extension discovery on this platform", ErrInvalid)
}
