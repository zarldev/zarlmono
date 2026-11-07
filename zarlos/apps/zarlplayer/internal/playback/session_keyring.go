package playback

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/devgianlu/go-librespot/session"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
)

var (
	ErrLegacySessionLocked         = errors.New("legacy playback session needs a one-time manual connection to migrate")
	ErrManualAuthorizationRequired = errors.New("manual playback authorization required")
	ErrSessionKeyringUnavailable   = errors.New("playback session keyring unavailable; unlock your desktop keyring and retry")
	ErrInvalidStoredSession        = errors.New("invalid stored playback session; reconnect manually")
	ErrStoredAccountMismatch       = errors.New("stored playback session belongs to a different account; connect manually")
)

const maxSessionData = 1 << 20

type keyringSession struct {
	Version  int    `json:"version"`
	Username string `json:"username"`
	DeviceID string `json:"device_id"`
	Data     []byte `json:"data"`
}

// SessionStore owns keyring-backed playback credentials for one profile and device directory.
type SessionStore struct {
	backend keyring.Backend
	profile string
	dir     string
}

// NewSessionStore selects a profile and credential directory without performing I/O.
func NewSessionStore(backend keyring.Backend, profile, dir string) SessionStore {
	return SessionStore{backend: backend, profile: profile, dir: dir}
}

func (s SessionStore) sessionProfile() string { return filepath.Join(s.profile, "playback-session-v2") }

// SessionChoice describes whether authentication can use a stored session, must pair, or must stop.
type SessionChoice uint8

const (
	SessionSkip SessionChoice = iota
	SessionStored
	SessionPair
)

// EnableCredentialKeyring configures native-only credential storage without performing I/O.
// Configuration must precede the first connection.
func (e *Engine) EnableCredentialKeyring(backend keyring.Backend, profile string) error {
	if backend == nil || profile == "" || strings.IndexByte(profile, 0) >= 0 {
		return errors.New("invalid playback keyring configuration")
	}
	e.op.Lock()
	defer e.op.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.run != nil || e.closed || e.credentialStore != nil {
		return errors.New("playback keyring already configured or connection started")
	}
	store := NewSessionStore(backend, profile, e.dir)
	e.credentialStore = &store
	return nil
}

func (e *Engine) PasswordlessSession() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.credentialStore != nil
}

// RestoreAutomatic never initiates device authorization or pairing.
func (e *Engine) RestoreAutomatic(ctx context.Context) error {
	if !e.PasswordlessSession() {
		return ErrManualAuthorizationRequired
	}
	return e.connect(ctx, "", nil, true, true, "")
}

// RestoreAutomaticForAccount restores only credentials for the expected account.
// It rejects another account before opening a Spotify connection and never pairs.
func (e *Engine) RestoreAutomaticForAccount(ctx context.Context, expectedAccount string) error {
	if expectedAccount == "" {
		return errors.New("expected playback account required")
	}
	if !e.PasswordlessSession() {
		return ErrManualAuthorizationRequired
	}
	return e.connect(ctx, "", nil, true, true, expectedAccount)
}

// Choose selects a credential path without keyring writes or network I/O.
// Automatic restoration skips missing credentials and never initiates pairing.
func (s SessionStore) Choose(saved SessionCredentials, loadErr error, restoreOnly, forceAuth bool, expectedAccount string) (SessionChoice, error) {
	if loadErr == nil && !forceAuth {
		if expectedAccount != "" && saved.Username != expectedAccount {
			return SessionSkip, ErrStoredAccountMismatch
		}
		return SessionStored, nil
	}
	if errors.Is(loadErr, os.ErrNotExist) {
		if restoreOnly {
			return SessionSkip, nil
		}
		return SessionPair, nil
	}
	if !restoreOnly && (forceAuth || errors.Is(loadErr, ErrLegacySessionLocked) || errors.Is(loadErr, ErrInvalidStoredSession)) {
		return SessionPair, nil
	}
	if loadErr != nil {
		return SessionSkip, loadErr
	}
	return SessionSkip, ErrManualAuthorizationRequired
}

func validateSession(creds storedSession, deviceID string) error {
	if creds.Username == "" || creds.DeviceID == "" || len(creds.Data) == 0 || len(creds.Data) > maxSessionData || creds.DeviceID != deviceID {
		return ErrInvalidStoredSession
	}
	return nil
}

// Load retrieves and validates credentials bound to deviceID. Legacy ciphertext is read-only.
// os.ErrNotExist means neither keyring nor legacy credentials exist.
// Backend and decryption errors are deliberately not exposed.
func (s SessionStore) Load(ctx context.Context, deviceID string) (SessionCredentials, error) {
	value, err := s.backend.Lookup(ctx, s.sessionProfile())
	if err == nil {
		if len(value) > 2*maxSessionData {
			return SessionCredentials{}, ErrInvalidStoredSession
		}
		var record keyringSession
		if json.Unmarshal([]byte(value), &record) != nil || record.Version != 2 {
			return SessionCredentials{}, ErrInvalidStoredSession
		}
		creds := SessionCredentials{Username: record.Username, DeviceID: record.DeviceID, Data: record.Data}
		if err := validateSession(creds, deviceID); err != nil {
			clear(creds.Data)
			return SessionCredentials{}, err
		}
		return creds, nil
	}
	if !errors.Is(err, keyring.ErrNotFound) {
		return SessionCredentials{}, sessionKeyringError(ctx)
	}
	_, err = os.Stat(filepath.Join(s.dir, credentialFile))
	if errors.Is(err, os.ErrNotExist) {
		return SessionCredentials{}, os.ErrNotExist
	}
	if err != nil {
		return SessionCredentials{}, ErrLegacySessionLocked
	}
	unlock, err := s.backend.Lookup(ctx, s.profile)
	if errors.Is(err, keyring.ErrNotFound) || errors.Is(err, keyring.ErrSecret) {
		return SessionCredentials{}, ErrLegacySessionLocked
	}
	if err != nil {
		return SessionCredentials{}, sessionKeyringError(ctx)
	}
	if unlock == "" {
		return SessionCredentials{}, ErrLegacySessionLocked
	}
	creds, err := loadCredentials(s.dir, unlock)
	if err != nil {
		return SessionCredentials{}, ErrLegacySessionLocked
	}
	if err := validateSession(creds, deviceID); err != nil {
		clear(creds.Data)
		return SessionCredentials{}, err
	}
	return creds, nil
}

func sessionKeyringError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return ErrSessionKeyringUnavailable
}

// Persist validates and stores authenticated credentials in the versioned keyring profile.
// It never modifies legacy ciphertext or its unlock secret.
func (s SessionStore) Persist(ctx context.Context, creds SessionCredentials) error {
	if err := validateSession(creds, creds.DeviceID); err != nil {
		return err
	}
	value, err := json.Marshal(keyringSession{Version: 2, Username: creds.Username, DeviceID: creds.DeviceID, Data: creds.Data})
	if err != nil {
		return ErrInvalidStoredSession
	}
	defer clear(value)
	if err := s.backend.Store(ctx, s.sessionProfile(), string(value)); err != nil {
		return fmt.Errorf("persist playback session: %w", sessionKeyringError(ctx))
	}
	return nil
}

func devicePairCredentials(onCode func(music.AuthCode)) session.DeviceAuthCredentials {
	return session.DeviceAuthCredentials{OnCode: func(code *session.DeviceAuthCode) {
		if onCode == nil {
			return
		}
		if code == nil {
			onCode(music.AuthCode{})
			return
		}
		onCode(music.AuthCode{URL: code.VerificationUrl, Code: code.UserCode, ExpiresAt: code.ExpiresAt})
	}}
}
