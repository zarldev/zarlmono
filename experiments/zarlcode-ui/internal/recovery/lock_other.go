//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package recovery

import (
	"errors"
	"os"
)

func lockDirectory(*os.Root) (*os.File, error) {
	return nil, errors.ErrUnsupported
}
