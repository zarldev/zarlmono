// Package keyring stores session unlock passphrases in the desktop Secret Service.
package keyring

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

const (
	lookupTimeout = 2 * time.Second
	storeTimeout  = 2 * time.Second
	formatPrefix  = "zarlplayer:v1:"
)

var (
	ErrNotFound    = music.ErrSecretNotFound
	ErrUnavailable = music.ErrSecretUnavailable
	ErrProfile     = errors.New("keyring: invalid profile")
	ErrSecret      = errors.New("keyring: invalid secret")
)

// Backend is the storage boundary for a profile's vault unlock passphrase.
// A missing item returns ErrNotFound; inaccessible or locked keyrings return ErrUnavailable.
type Backend interface {
	Lookup(context.Context, string) (string, error)
	Store(context.Context, string, string) error
}

// Runner executes a bounded Secret Service command.
type Runner interface {
	Run(context.Context, []string, string, bool) ([]byte, error)
}

type commandRunner struct{}

func (commandRunner) Run(ctx context.Context, args []string, stdin string, capture bool) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "secret-tool", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.Stderr = io.Discard
	if capture {
		var out bytes.Buffer
		cmd.Stdout = &out
		err := cmd.Run() // waits for the child even on cancellation
		return out.Bytes(), err
	}
	cmd.Stdout = io.Discard
	return nil, cmd.Run()
}

// Desktop uses secret-tool (Secret Service); it never writes a plaintext file.
// Zero-value Desktop uses the real desktop keyring. Calls are bounded by their
// own deadlines, and Lookup is suitable for a short background startup attempt.
type Desktop struct{ runner Runner }

// NewDesktop uses runner to execute Secret Service commands.
func NewDesktop(runner Runner) Desktop { return Desktop{runner: runner} }

var _ Backend = (*Desktop)(nil)

func (d Desktop) command() Runner {
	if d.runner != nil {
		return d.runner
	}
	return commandRunner{}
}

func attributes(profile string) ([]string, error) {
	if profile == "" || strings.IndexByte(profile, 0) >= 0 {
		return nil, ErrProfile
	}
	path, err := filepath.Abs(profile)
	if err != nil {
		return nil, ErrProfile
	}
	sum := sha256.Sum256([]byte(path))
	return []string{"application", "zarlplayer", "profile", hex.EncodeToString(sum[:])}, nil
}

func (d Desktop) Lookup(ctx context.Context, profile string) (string, error) {
	attrs, err := attributes(profile)
	if err != nil {
		return "", err
	}
	commandCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	out, err := d.command().Run(commandCtx, append([]string{"lookup"}, attrs...), "", true)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if commandCtx.Err() != nil {
		return "", ErrUnavailable
	}
	if err != nil {
		var exit *exec.ExitError
		if len(out) == 0 && errors.As(err, &exit) && exit.ExitCode() == 1 {
			return "", ErrNotFound
		}
		return "", ErrUnavailable // never expose subprocess stderr or error text
	}
	if len(out) == 0 {
		return "", ErrNotFound
	}
	// secret-tool appends one line ending to the encoded value.
	encoded := strings.TrimSuffix(string(out), "\n")
	if !strings.HasPrefix(encoded, formatPrefix) || strings.ContainsAny(encoded, "\r\n") {
		return "", ErrSecret // legacy/raw items need manual unlock
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(encoded, formatPrefix))
	if err != nil || len(decoded) == 0 || bytes.IndexByte(decoded, 0) >= 0 {
		return "", ErrSecret
	}
	return string(decoded), nil
}

func (d Desktop) Store(ctx context.Context, profile, secret string) error {
	attrs, err := attributes(profile)
	if err != nil {
		return err
	}
	if secret == "" || strings.IndexByte(secret, 0) >= 0 {
		return ErrSecret
	}
	commandCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	args := append([]string{"store", "--label=zarlplayer session unlock"}, attrs...)
	encoded := formatPrefix + base64.StdEncoding.EncodeToString([]byte(secret))
	_, err = d.command().Run(commandCtx, args, encoded, false)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if commandCtx.Err() != nil || err != nil {
		return ErrUnavailable
	}
	return nil
}
