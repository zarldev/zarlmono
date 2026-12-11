package playback

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/zarldev/zarlmono/zkit/vault"
)

const credentialFile = "session.enc"
const purpose = "zarlplayer/spotify/ap-session/v1"

// SessionCredentials contains reusable authenticated session data for encrypted persistence.
// Data is owned by its caller and should be cleared after use.
type SessionCredentials struct {
	Username string `json:"username"`
	Data     []byte `json:"data"`
	DeviceID string `json:"device_id"`
}

type storedSession = SessionCredentials

// LegacyCredentialStore persists passphrase-encrypted sessions for manual connection
// and migration from the legacy on-disk format.
type LegacyCredentialStore struct{ dir string }

// NewLegacyCredentialStore selects the on-disk credential directory without I/O.
func NewLegacyCredentialStore(dir string) LegacyCredentialStore {
	return LegacyCredentialStore{dir: dir}
}

// Save atomically encrypts and persists authenticated session credentials.
func (s LegacyCredentialStore) Save(passphrase string, creds SessionCredentials) error {
	return saveCredentials(s.dir, passphrase, creds)
}

// Load decrypts an existing session and verifies its authenticated account.
func (s LegacyCredentialStore) Load(passphrase string) (SessionCredentials, error) {
	return loadCredentials(s.dir, passphrase)
}

type sealedSession struct {
	Header   vault.Header     `json:"header"`
	Wrapped  vault.WrappedDEK `json:"wrapped"`
	Envelope vault.Envelope   `json:"envelope"`
	Account  string           `json:"account"`
}

func accountID(username string) string {
	h := sha256.Sum256([]byte(username))
	return hex.EncodeToString(h[:])
}
func aad(account string) []byte { return []byte(purpose + ":" + account) }
func saveCredentials(dir, passphrase string, creds storedSession) error {
	if passphrase == "" || creds.Username == "" || len(creds.Data) == 0 {
		return errors.New("passphrase and authenticated credentials required")
	}
	raw, err := json.Marshal(creds)
	if err != nil {
		return err
	}
	defer clear(raw)
	password := []byte(passphrase)
	defer clear(password)
	header, wrapped, s, err := vault.Initialize(password)
	if err != nil {
		return fmt.Errorf("initialize credential vault: %w", err)
	}
	defer s.Close()
	account := accountID(creds.Username)
	envelope, err := s.Seal(raw, aad(account))
	if err != nil {
		return fmt.Errorf("seal credentials: %w", err)
	}
	encoded, err := json.Marshal(sealedSession{header, wrapped, envelope, account})
	if err != nil {
		return err
	}
	return atomicSecret(dir, credentialFile, encoded)
}
func loadCredentials(dir, passphrase string) (storedSession, error) {
	var result storedSession
	raw, err := os.ReadFile(filepath.Join(dir, credentialFile))
	if err != nil {
		return result, err
	}
	if len(raw) > 1<<20 {
		return result, errors.New("credential file too large")
	}
	var record sealedSession
	if err = json.Unmarshal(raw, &record); err != nil {
		return result, fmt.Errorf("decode credential envelope: %w", err)
	}
	password := []byte(passphrase)
	defer clear(password)
	s, err := vault.Unlock(password, record.Header, record.Wrapped)
	if err != nil {
		return result, fmt.Errorf("unlock credentials: %w", err)
	}
	defer s.Close()
	plaintext, err := s.Open(record.Envelope, aad(record.Account))
	if err != nil {
		return result, fmt.Errorf("open credentials: %w", err)
	}
	defer clear(plaintext)
	if err = json.Unmarshal(plaintext, &result); err != nil {
		return storedSession{}, fmt.Errorf("decode credentials: %w", err)
	}
	if result.Username == "" || len(result.Data) == 0 || accountID(result.Username) != record.Account {
		clear(result.Data)
		return storedSession{}, errors.New("credential account mismatch")
	}
	return result, nil
}
func atomicSecret(dir, name string, data []byte) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Chmod(0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	return d.Sync()
}

// CaptureSessionCredentials copies borrowed native credential bytes for temporary
// persistence. Clearing the returned Data must not affect the native session.
func CaptureSessionCredentials(username string, data []byte, deviceID string) SessionCredentials {
	return SessionCredentials{Username: username, Data: append([]byte(nil), data...), DeviceID: deviceID}
}
