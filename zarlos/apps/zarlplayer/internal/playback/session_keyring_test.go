package playback_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

const maxSessionData = 1 << 20

type keyringSession struct {
	Version  int    `json:"version"`
	Username string `json:"username"`
	DeviceID string `json:"device_id"`
	Data     []byte `json:"data"`
}

type fakeSessionRing struct {
	mu     sync.Mutex
	items  map[string]string
	err    error
	calls  int
	stores int
}

func (f *fakeSessionRing) Lookup(_ context.Context, profile string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	v, ok := f.items[profile]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return v, nil
}
func (f *fakeSessionRing) Store(_ context.Context, profile, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.stores++
	f.items[profile] = value
	return nil
}
func newFakeRing() *fakeSessionRing { return &fakeSessionRing{items: map[string]string{}} }
func testEngine(t *testing.T, ring *fakeSessionRing, profile string) (*playback.Engine, playback.SessionStore) {
	t.Helper()
	dir := filepath.Join(profile, "credentials")
	e := playback.New(dir)
	if err := e.EnableCredentialKeyring(ring, profile); err != nil {
		t.Fatal(err)
	}
	return e, playback.NewSessionStore(ring, profile, dir)
}
func sessionProfile(profile string) string { return filepath.Join(profile, "playback-session-v2") }
func deviceID(t *testing.T, profile string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(profile, "credentials", "device-id"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

func TestSessionKeyringRoundtripAndIsolation(t *testing.T) {
	ctx := t.Context()
	ring := newFakeRing()
	p := t.TempDir()
	e, store := testEngine(t, ring, p)
	if !e.PasswordlessSession() || ring.calls != 0 {
		t.Fatal("configuration performed I/O")
	}
	creds := playback.SessionCredentials{Username: "authenticated", DeviceID: "device", Data: []byte("native-secret")}
	if err := store.Persist(ctx, creds); err != nil {
		t.Fatal(err)
	}
	if _, ok := ring.items[p]; ok {
		t.Fatal("overwrote legacy unlock")
	}
	var record keyringSession
	if err := json.Unmarshal([]byte(ring.items[sessionProfile(p)]), &record); err != nil || record.Version != 2 {
		t.Fatalf("invalid version: %v", err)
	}
	got, err := store.Load(ctx, "device")
	if err != nil || got.Username != creds.Username || string(got.Data) != string(creds.Data) {
		t.Fatalf("roundtrip: %v", err)
	}
	clear(got.Data)
	_, other := testEngine(t, ring, t.TempDir())
	if _, err = other.Load(ctx, "device"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("profile isolation: %v", err)
	}
	if _, err = store.Load(ctx, "other"); !errors.Is(err, playback.ErrInvalidStoredSession) {
		t.Fatalf("device mismatch: %v", err)
	}
}

func TestSessionKeyringInvalidRecords(t *testing.T) {
	ctx := t.Context()
	ring := newFakeRing()
	p := t.TempDir()
	_, store := testEngine(t, ring, p)
	for _, value := range []string{"not-json", `{"version":1,"username":"u","device_id":"d","data":"YQ=="}`, `{"version":2,"username":"","device_id":"d","data":"YQ=="}`, strings.Repeat("x", 2*maxSessionData+1)} {
		ring.items[sessionProfile(p)] = value
		if _, err := store.Load(ctx, "d"); !errors.Is(err, playback.ErrInvalidStoredSession) {
			t.Fatalf("invalid record: %v", err)
		}
	}
	oversize, err := json.Marshal(keyringSession{Version: 2, Username: "u", DeviceID: "d", Data: make([]byte, maxSessionData+1)})
	if err != nil {
		t.Fatal(err)
	}
	ring.items[sessionProfile(p)] = string(oversize)
	if _, err := store.Load(ctx, "d"); !errors.Is(err, playback.ErrInvalidStoredSession) {
		t.Fatalf("oversized record: %v", err)
	}
	if err := store.Persist(ctx, playback.SessionCredentials{Username: "u", DeviceID: "d", Data: make([]byte, maxSessionData+1)}); !errors.Is(err, playback.ErrInvalidStoredSession) {
		t.Fatalf("oversized data: %v", err)
	}
}

func TestLegacyMigrationReadOnly(t *testing.T) {
	ctx := t.Context()
	ring := newFakeRing()
	p := t.TempDir()
	e, store := testEngine(t, ring, p)
	dir := filepath.Join(p, "credentials")
	if err := playback.NewLegacyCredentialStore(dir).Save("legacy-unlock", playback.SessionCredentials{Username: "u", DeviceID: "d", Data: []byte("session")}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "session.enc")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.RestoreAutomatic(ctx); !errors.Is(err, playback.ErrLegacySessionLocked) {
		t.Fatalf("missing unlock: %v", err)
	}
	ring.items[p] = "legacy-unlock"
	creds, err := store.Load(ctx, "d")
	if err != nil || creds.Username != "u" {
		t.Fatalf("legacy load: %v", err)
	}
	if err = store.Persist(ctx, creds); err != nil {
		t.Fatal(err)
	}
	clear(creds.Data)
	got, err := store.Load(ctx, "d")
	if err != nil || got.Username != "u" {
		t.Fatalf("migrated load: %v", err)
	}
	clear(got.Data)
	after, err := os.ReadFile(file)
	if err != nil || string(after) != string(before) {
		t.Fatal("legacy ciphertext changed")
	}
}

func TestAutomaticRestoreStopsBeforeNetwork(t *testing.T) {
	ring := newFakeRing()
	e, _ := testEngine(t, ring, t.TempDir())
	if err := e.RestoreAutomatic(t.Context()); err != nil || e.Snapshot().Ready {
		t.Fatalf("fresh restore: %v", err)
	}
	ring.err = keyring.ErrUnavailable
	if err := e.RestoreAutomatic(t.Context()); !errors.Is(err, playback.ErrSessionKeyringUnavailable) || e.Snapshot().Ready {
		t.Fatalf("locked restore: %v", err)
	}
	e.ForceAuthorization()
	if err := e.RestoreAutomatic(t.Context()); !errors.Is(err, playback.ErrManualAuthorizationRequired) {
		t.Fatalf("forced restore: %v", err)
	}
}

func TestNativeInvalidSessionChoiceAndAutomaticAbort(t *testing.T) {
	ctx := t.Context()
	ring := newFakeRing()
	p := t.TempDir()
	e, store := testEngine(t, ring, p)
	for _, bad := range []string{"not-json", `{"version":2,"username":"broken","device_id":"wrong","data":"YQ=="}`} {
		ring.items[sessionProfile(p)] = bad
		if err := e.RestoreAutomaticForAccount(ctx, "account-a"); !errors.Is(err, playback.ErrInvalidStoredSession) {
			t.Fatalf("automatic malformed/device-mismatched restore: %v", err)
		}
		if e.Snapshot().Ready || ring.stores != 0 || ring.items[sessionProfile(p)] != bad {
			t.Fatal("automatic restore connected or modified bad record")
		}
	}
	bad := ring.items[sessionProfile(p)]
	saved, loadErr := store.Load(ctx, deviceID(t, p))
	if !errors.Is(loadErr, playback.ErrInvalidStoredSession) {
		t.Fatalf("malformed load: %v", loadErr)
	}
	choice, err := store.Choose(saved, loadErr, false, false, "")
	if err != nil || choice != playback.SessionPair {
		t.Fatalf("explicit choice: %v, %v", choice, err)
	}
	if ring.stores != 0 || ring.items[sessionProfile(p)] != bad {
		t.Fatal("selection overwrote record before successful authentication")
	}
	for _, loadErr := range []error{playback.ErrInvalidStoredSession, playback.ErrLegacySessionLocked, os.ErrNotExist} {
		choice, err = store.Choose(playback.SessionCredentials{}, loadErr, true, false, "account-a")
		if errors.Is(loadErr, os.ErrNotExist) {
			if err != nil || choice != playback.SessionSkip {
				t.Fatalf("missing automatic choice: %v, %v", choice, err)
			}
		} else if !errors.Is(err, loadErr) || choice == playback.SessionPair {
			t.Fatalf("unsafe automatic choice: %v, %v", choice, err)
		}
	}
}

func TestAutomaticAccountBindingBeforeNetwork(t *testing.T) {
	ctx := t.Context()
	ring := newFakeRing()
	p := t.TempDir()
	e, store := testEngine(t, ring, p)
	// A missing automatic session creates the stable device identity without opening a connection.
	if err := e.RestoreAutomatic(ctx); err != nil {
		t.Fatal(err)
	}
	ring.calls = 0
	record, err := json.Marshal(keyringSession{Version: 2, Username: "account-b", DeviceID: deviceID(t, p), Data: []byte("secret")})
	if err != nil {
		t.Fatal(err)
	}
	ring.items[sessionProfile(p)] = string(record)
	if err := e.RestoreAutomaticForAccount(ctx, ""); err == nil || ring.calls != 0 {
		t.Fatalf("empty account did not abort before lookup: %v", err)
	}
	if err := e.RestoreAutomaticForAccount(ctx, "account-a"); !errors.Is(err, playback.ErrStoredAccountMismatch) || strings.Contains(err.Error(), "account-b") {
		t.Fatalf("account mismatch not sanitized: %v", err)
	}
	if e.Snapshot().Ready || ring.stores != 0 || ring.items[sessionProfile(p)] != string(record) {
		t.Fatal("mismatched restore connected or changed keyring")
	}
	saved, err := store.Load(ctx, deviceID(t, p))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(saved.Data)
	choice, err := store.Choose(saved, nil, true, false, "account-b")
	if err != nil || choice != playback.SessionStored {
		t.Fatalf("matching account choice: %v, %v", choice, err)
	}
}
