package service_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/libraryauth"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

type remainingKeyring struct {
	mu                  sync.Mutex
	lookups, stores     int
	profile, secret     string
	lookupErr, storeErr error
}

func (k *remainingKeyring) Lookup(ctx context.Context, profile string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.lookups++
	k.profile = profile
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return k.secret, k.lookupErr
}
func (k *remainingKeyring) Store(ctx context.Context, profile, secret string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.stores++
	k.profile, k.secret = profile, secret
	if err := ctx.Err(); err != nil {
		return err
	}
	return k.storeErr
}
func (k *remainingKeyring) snapshot() (int, int, string, string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.lookups, k.stores, k.profile, k.secret
}

type remainingPasswordlessEngine struct {
	*fixtureEngine
	muAuth                        sync.Mutex
	automatic, connects, restores int
	autoErr, accountErr           error
	noSession                     bool
	restoredAccount, expected     string
	entered, canceled, release    chan struct{}
}

func (e *remainingPasswordlessEngine) PasswordlessSession() bool { return true }
func (e *remainingPasswordlessEngine) Connect(ctx context.Context, pass string, code func(music.AuthCode)) error {
	e.muAuth.Lock()
	e.connects++
	e.muAuth.Unlock()
	return e.fixtureEngine.Connect(ctx, pass, code)
}
func (e *remainingPasswordlessEngine) Restore(ctx context.Context, _ string) error {
	e.muAuth.Lock()
	e.restores++
	e.muAuth.Unlock()
	return nil
}
func (e *remainingPasswordlessEngine) RestoreAutomaticForAccount(ctx context.Context, expected string) error {
	e.muAuth.Lock()
	e.expected = expected
	failure := e.accountErr
	e.muAuth.Unlock()
	if failure != nil {
		return failure
	}
	return e.RestoreAutomatic(ctx)
}
func (e *remainingPasswordlessEngine) RestoreAutomatic(ctx context.Context) error {
	e.muAuth.Lock()
	e.automatic++
	failure, noSession, account := e.autoErr, e.noSession, e.restoredAccount
	entered, canceled, release := e.entered, e.canceled, e.release
	e.muAuth.Unlock()
	if entered != nil {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return ctx.Err()
	}
	if failure != nil {
		return failure
	}
	if noSession {
		return nil
	}
	if account == "" {
		account = "a"
	}
	e.mu.Lock()
	e.state = music.Playback{Ready: true, Account: account}
	e.mu.Unlock()
	return nil
}
func (e *remainingPasswordlessEngine) counts() (int, int, int, string) {
	e.muAuth.Lock()
	defer e.muAuth.Unlock()
	return e.automatic, e.connects, e.restores, e.expected
}
func passwordlessExternalFixture(t *testing.T, account string) (*service.Service, *remainingPasswordlessEngine, *remainingKeyring, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := library.Open(filepath.Join(dir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	e := &remainingPasswordlessEngine{fixtureEngine: &fixtureEngine{}}
	s := service.New(t.Context(), store, e, dir, account)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	k := &remainingKeyring{secret: "legacy unlock"}
	s.EnableDesktopKeyring(k)
	if err := s.EnableSavedLibrary(&catalogFixturePendingSavedLibrary{}); err != nil {
		t.Fatal(err)
	}
	return s, e, k, dir
}

func TestPasswordlessStartup(t *testing.T) {
	t.Run("known account", func(t *testing.T) {
		s, e, k, dir := passwordlessExternalFixture(t, "a")
		if !s.PasswordlessSession() {
			t.Fatal("capability hidden")
		}
		if err := s.Restore(t.Context()); err != nil {
			t.Fatal(err)
		}
		a, c, r, _ := e.counts()
		l, w, _, _ := k.snapshot()
		if a != 1 || c != 0 || r != 0 || l != 0 || w != 0 {
			t.Fatal("native startup used legacy credentials or pairing")
		}
		if service.LastAccount(dir) != "a" || !s.Snapshot().Ready || s.SessionStatus() != "" {
			t.Fatal("verified account not finalized")
		}
	})
	t.Run("fresh account", func(t *testing.T) {
		s, e, k, _ := passwordlessExternalFixture(t, "")
		if err := s.Restore(t.Context()); err != nil {
			t.Fatal(err)
		}
		a, c, r, _ := e.counts()
		l, _, _, _ := k.snapshot()
		if a != 0 || c != 0 || r != 0 || l != 0 {
			t.Fatal("fresh startup accessed credentials")
		}
	})
	t.Run("no session", func(t *testing.T) {
		s, e, k, _ := passwordlessExternalFixture(t, "a")
		e.noSession = true
		if err := s.Restore(t.Context()); err != nil {
			t.Fatal(err)
		}
		a, c, r, _ := e.counts()
		l, _, _, _ := k.snapshot()
		if a != 1 || c != 0 || r != 0 || l != 0 || s.Snapshot().Ready {
			t.Fatal("missing session initiated authentication")
		}
	})
	t.Run("error sanitized", func(t *testing.T) {
		s, e, k, _ := passwordlessExternalFixture(t, "a")
		e.autoErr = errors.New("provider secret leakage")
		err := s.Restore(t.Context())
		if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "unlock the desktop keyring or connect once") || s.SessionStatus() != err.Error() {
			t.Fatalf("warning: %v, status %q", err, s.SessionStatus())
		}
		_, c, r, _ := e.counts()
		l, w, _, _ := k.snapshot()
		if c != 0 || r != 0 || l != 0 || w != 0 {
			t.Fatal("error triggered legacy auth")
		}
	})
}
func TestPasswordlessConnectDoesNotStoreLegacyUnlock(t *testing.T) {
	s, e, k, dir := passwordlessExternalFixture(t, "")
	if err := s.Connect(t.Context(), "", nil); err != nil {
		t.Fatal(err)
	}
	_, c, _, _ := e.counts()
	_, w, _, _ := k.snapshot()
	if c != 1 || w != 0 || service.LastAccount(dir) != "a" || s.SessionStatus() != "" {
		t.Fatal("connection did not finalize or stored legacy unlock")
	}
}
func TestPasswordlessRestoreCloseCancellation(t *testing.T) {
	s, e, k, dir := passwordlessExternalFixture(t, "a")
	e.entered, e.canceled, e.release = make(chan struct{}), make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	ctx := t.Context()
	go func() { result <- s.Restore(ctx) }()
	remainingWait(t, e.entered)
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	remainingWait(t, e.canceled)
	select {
	case <-closed:
		t.Fatal("Close returned before native restore finished")
	default:
	}
	close(e.release)
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("restore returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("restore did not finish")
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not finish")
	}
	_, c, r, _ := e.counts()
	l, _, _, _ := k.snapshot()
	if c != 0 || r != 0 || l != 0 || service.LastAccount(dir) != "" {
		t.Fatal("canceled restore modified account")
	}
}
func TestPasswordlessRestoreForAccount(t *testing.T) {
	s, e, k, dir := passwordlessExternalFixture(t, "a")
	if err := s.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	a, c, r, expected := e.counts()
	l, _, _, _ := k.snapshot()
	if expected != "a" || a != 1 || r != 0 || c != 0 || l != 0 || service.LastAccount(dir) != "a" {
		t.Fatalf("account-bound restore not preferred: expected=%q automatic=%d", expected, a)
	}
}

// An engine without the account-bound capability exercises the legacy fallback.
type remainingLegacyPasswordlessEngine struct {
	*fixtureEngine
	muAuth    sync.Mutex
	automatic int
	account   string
}

func (*remainingLegacyPasswordlessEngine) PasswordlessSession() bool { return true }
func (e *remainingLegacyPasswordlessEngine) RestoreAutomatic(context.Context) error {
	e.muAuth.Lock()
	e.automatic++
	e.muAuth.Unlock()
	e.mu.Lock()
	e.state = music.Playback{Ready: true, Account: e.account}
	e.mu.Unlock()
	return nil
}
func TestPasswordlessAccountMismatchWarning(t *testing.T) {
	for _, tc := range []struct {
		name  string
		aware bool
	}{{"account-bound rejection", true}, {"legacy fallback ready with another account", false}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			store, err := library.Open(filepath.Join(dir, "library.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			original := []byte(`{"account":"a"}`)
			if err := os.WriteFile(filepath.Join(dir, "account.json"), original, 0600); err != nil {
				t.Fatal(err)
			}
			var engine service.Engine
			var aware *remainingPasswordlessEngine
			var legacy *remainingLegacyPasswordlessEngine
			if tc.aware {
				aware = &remainingPasswordlessEngine{fixtureEngine: &fixtureEngine{}, accountErr: errors.New("stored username other-account secret")}
				engine = aware
			} else {
				legacy = &remainingLegacyPasswordlessEngine{fixtureEngine: &fixtureEngine{}, account: "b"}
				engine = legacy
			}
			s := service.New(t.Context(), store, engine, dir, "a")
			t.Cleanup(func() { _ = s.Close() })
			k := &remainingKeyring{}
			s.EnableDesktopKeyring(k)
			err = s.Restore(t.Context())
			if err == nil || strings.Contains(err.Error(), "other-account") || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "unlock the desktop keyring or connect once") || s.SessionStatus() != err.Error() {
				t.Fatalf("unsafe warning: %v; status %q", err, s.SessionStatus())
			}
			if tc.aware {
				a, _, _, expected := aware.counts()
				if expected != "a" || a != 0 {
					t.Fatalf("account-bound error fell back: expected=%q automatic=%d", expected, a)
				}
			} else if legacy.automatic != 1 || !s.Snapshot().Ready {
				t.Fatal("legacy fallback did not expose mismatched ready account")
			}
			data, readErr := os.ReadFile(filepath.Join(dir, "account.json"))
			l, w, _, _ := k.snapshot()
			if readErr != nil || string(data) != string(original) || l != 0 || w != 0 || service.LastAccount(dir) != "a" {
				t.Fatalf("mismatched account finalized or accessed credentials: file=%q readErr=%v", data, readErr)
			}
		})
	}
}
func remainingWait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for shutdown")
	}
}

// The legacy session provider remains separate from passwordless automatic restoration.
type remainingRestoreEngine struct {
	*fixtureEngine
	muAuth                     sync.Mutex
	connects, restores         int
	restoreErr                 error
	secret                     string
	entered, canceled, release chan struct{}
	hold                       string
}

func (e *remainingRestoreEngine) Connect(ctx context.Context, pass string, code func(music.AuthCode)) error {
	e.muAuth.Lock()
	e.connects++
	hold, entered, canceled, release := e.hold, e.entered, e.canceled, e.release
	e.muAuth.Unlock()
	if hold == "connect" {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return ctx.Err()
	}
	return e.fixtureEngine.Connect(ctx, pass, code)
}
func (e *remainingRestoreEngine) Restore(ctx context.Context, secret string) error {
	e.muAuth.Lock()
	e.restores++
	e.secret = secret
	failure := e.restoreErr
	hold, entered, canceled, release := e.hold, e.entered, e.canceled, e.release
	e.muAuth.Unlock()
	if hold == "restore" {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return ctx.Err()
	}
	if failure != nil {
		return failure
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	e.state = music.Playback{Ready: true, Account: "a"}
	e.mu.Unlock()
	return nil
}
func (e *remainingRestoreEngine) authSnapshot() (int, int, string) {
	e.muAuth.Lock()
	defer e.muAuth.Unlock()
	return e.connects, e.restores, e.secret
}
func rememberedExternalFixture(t *testing.T) (*service.Service, *remainingRestoreEngine, *remainingKeyring, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := library.Open(filepath.Join(dir, "library.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	e := &remainingRestoreEngine{fixtureEngine: &fixtureEngine{}}
	s := service.New(t.Context(), store, e, dir, "")
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, e, &remainingKeyring{secret: "unlock value"}, dir
}
func remainingSessionFile(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "credentials", "session.enc")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("encrypted fixture"), 0600); err != nil {
		t.Fatal(err)
	}
}
func TestRestoreRequiresExistingEncryptedSession(t *testing.T) {
	s, e, k, _ := rememberedExternalFixture(t)
	s.EnableDesktopKeyring(k)
	if err := s.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	l, _, _, _ := k.snapshot()
	c, r, _ := e.authSnapshot()
	if l != 0 || r != 0 || c != 0 {
		t.Fatal("fresh profile contacted credentials or engine")
	}
}
func TestRestoreWithoutBackendAndKeyringMiss(t *testing.T) {
	s, e, k, dir := rememberedExternalFixture(t)
	remainingSessionFile(t, dir)
	if err := s.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, r, _ := e.authSnapshot()
	if r != 0 {
		t.Fatal("restore called without backend")
	}
	k.lookupErr = keyring.ErrUnavailable
	s.EnableDesktopKeyring(k)
	if err := s.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	k.lookupErr = keyring.ErrNotFound
	if err := s.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	c, r, _ := e.authSnapshot()
	l, _, _, _ := k.snapshot()
	if c != 0 || r != 0 || l != 2 {
		t.Fatal("missing or locked keyring initiated auth")
	}
}
func TestRestoreUsesOnlyEngineRestoreAndFinalizesAccount(t *testing.T) {
	s, e, k, dir := rememberedExternalFixture(t)
	remainingSessionFile(t, dir)
	s.EnableDesktopKeyring(k)
	if err := s.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	c, r, secret := e.authSnapshot()
	_, w, profile, key := k.snapshot()
	if r != 1 || c != 0 || secret != key || profile != dir || w != 0 {
		t.Fatal("restore initiated pairing or stored secret")
	}
	if service.LastAccount(dir) != "a" || !s.Snapshot().Ready {
		t.Fatal("account not finalized")
	}
}
func TestRestoreFailureSanitizedWithoutPairing(t *testing.T) {
	s, e, k, dir := rememberedExternalFixture(t)
	remainingSessionFile(t, dir)
	s.EnableDesktopKeyring(k)
	e.restoreErr = errors.New("sensitive unlock value")
	if err := s.Restore(t.Context()); err == nil || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("unsanitized error: %v", err)
	}
	c, _, _ := e.authSnapshot()
	_, w, _, _ := k.snapshot()
	if c != 0 || w != 0 || service.LastAccount(dir) != "" {
		t.Fatal("failed restore paired or saved account")
	}
}
func TestConnectStoresOnlyAfterAccountWriteAndFailureIsNonfatal(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "store succeeds", true: "store fails"}[failed], func(t *testing.T) {
			s, e, k, dir := rememberedExternalFixture(t)
			s.EnableDesktopKeyring(k)
			if failed {
				k.storeErr = errors.New("sensitive secret")
			}
			if err := s.Connect(t.Context(), "my unlock", nil); err != nil {
				t.Fatal(err)
			}
			c, _, _ := e.authSnapshot()
			_, w, profile, secret := k.snapshot()
			if c != 1 || w != 1 || profile != dir || secret != "my unlock" || service.LastAccount(dir) != "a" {
				t.Fatal("connection not finalized/stored")
			}
			if failed && (s.SessionStatus() == "" || strings.Contains(s.SessionStatus(), "sensitive")) {
				t.Fatal("missing or unsanitized warning")
			}
			if !failed && s.SessionStatus() != "" {
				t.Fatal("unexpected warning")
			}
			if !s.Snapshot().Ready {
				t.Fatal("store error disconnected playback")
			}
		})
	}
}
func TestRestoreCancellationDoesNotLookupOrPair(t *testing.T) {
	s, e, k, dir := rememberedExternalFixture(t)
	remainingSessionFile(t, dir)
	s.EnableDesktopKeyring(k)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(s.Restore(ctx), context.Canceled) {
		t.Fatal("cancellation not propagated")
	}
	l, _, _, _ := k.snapshot()
	c, r, _ := e.authSnapshot()
	if l != 0 || c != 0 || r != 0 {
		t.Fatal("cancelled restore performed work")
	}
}

type remainingHeldKeyring struct{ entered, canceled, release chan struct{} }

func (k *remainingHeldKeyring) Lookup(ctx context.Context, _ string) (string, error) {
	close(k.entered)
	<-ctx.Done()
	close(k.canceled)
	<-k.release
	return "", ctx.Err()
}
func (*remainingHeldKeyring) Store(context.Context, string, string) error { return nil }
func TestCloseCancelsAndJoinsBackgroundSessionCommands(t *testing.T) {
	for _, kind := range []string{"keyring", "restore", "connect"} {
		t.Run(kind, func(t *testing.T) {
			s, e, k, dir := rememberedExternalFixture(t)
			remainingSessionFile(t, dir)
			entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var command func() error
			switch kind {
			case "keyring":
				s.EnableDesktopKeyring(&remainingHeldKeyring{entered, canceled, release})
				command = func() error { return s.Restore(t.Context()) }
			case "restore":
				e.hold, e.entered, e.canceled, e.release = kind, entered, canceled, release
				s.EnableDesktopKeyring(k)
				command = func() error { return s.Restore(t.Context()) }
			case "connect":
				e.hold, e.entered, e.canceled, e.release = kind, entered, canceled, release
				command = func() error { return s.Connect(t.Context(), "unlock", nil) }
			}
			result := make(chan error, 1)
			go func() { result <- command() }()
			remainingWait(t, entered)
			closed := make(chan error, 1)
			go func() { closed <- s.Close() }()
			remainingWait(t, canceled)
			select {
			case err := <-closed:
				t.Fatalf("Close returned before command completed: %v", err)
			default:
			}
			close(release)
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("command error = %v, want cancellation", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("command not joined")
			}
			select {
			case err := <-closed:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("Close did not finish")
			}
			if service.LastAccount(dir) != "" {
				t.Fatal("shutdown installed an account")
			}
		})
	}
}
func TestCommandsAfterCloseDoNotAccessKeyringOrEngine(t *testing.T) {
	s, e, k, dir := rememberedExternalFixture(t)
	remainingSessionFile(t, dir)
	s.EnableDesktopKeyring(k)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore(t.Context()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Restore: %v", err)
	}
	if err := s.Connect(t.Context(), "unlock", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Connect: %v", err)
	}
	l, w, _, _ := k.snapshot()
	c, r, _ := e.authSnapshot()
	if l != 0 || w != 0 || r != 0 || c != 0 || service.LastAccount(dir) != "" {
		t.Fatal("post-close command performed session work")
	}
}

type remainingLyricsFallback struct {
	mu      sync.Mutex
	calls   int
	query   music.Track
	value   music.Lyrics
	failure error
	block   bool
}

func (f *remainingLyricsFallback) Lyrics(ctx context.Context, track music.Track) (music.Lyrics, error) {
	f.mu.Lock()
	f.calls++
	f.query = track
	value, failure, block := f.value, f.failure, f.block
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return music.Lyrics{}, ctx.Err()
	}
	return value, failure
}
func (f *remainingLyricsFallback) snapshot() (int, music.Track) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.query
}
func remainingLyricsDetails(t *testing.T, s *service.Service) music.Result {
	t.Helper()
	r, err := s.Get(t.Context(), music.LYRICS, migratedLyricsA, music.Query{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func TestProductionLyricsPartialSnapshotUsesExactStoredMetadata(t *testing.T) {
	s, store, e := newMigrationLyricsFixture(t)
	e.mu.Lock()
	e.state.Track = music.Track{URI: migratedLyricsA, Title: "partial"}
	e.mu.Unlock()
	full := music.Track{URI: migratedLyricsA, Title: "stored title", Artist: "stored artist", Album: "stored album", DurationMS: 123000}
	if err := store.PutTrackMetadata(t.Context(), "a", []music.Track{full}, time.Now()); err != nil {
		t.Fatal(err)
	}
	retry := time.Now().Add(5 * time.Minute)
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: retry}); err != nil {
		t.Fatal(err)
	}
	fallback := &remainingLyricsFallback{value: music.Lyrics{TrackURI: migratedLyricsA, Lines: []music.LyricLine{{Text: "actual text"}}}}
	s.EnableLyricsFallback(fallback)
	r := remainingLyricsDetails(t, s)
	calls, query := fallback.snapshot()
	if r.Value.(music.LyricsDetails).Document.Lines[0].Text != "actual text" || calls != 1 || query.URI != full.URI || query.Title != full.Title || query.Artist != full.Artist || query.Album != full.Album || query.DurationMS != full.DurationMS || e.count() != 0 {
		t.Fatalf("result=%+v query=%+v calls=%d native=%d", r, query, calls, e.count())
	}
	record, _, err := store.GetLyrics(t.Context(), "a", migratedLyricsA)
	if err != nil || record.RetryAt.Sub(retry) > time.Millisecond || retry.Sub(record.RetryAt) > time.Millisecond {
		t.Fatalf("changed native cooldown: %+v %v", record, err)
	}
}
func TestProductionLyricsMissingCanonicalMetadataDoesNotSearch(t *testing.T) {
	s, store, e := newMigrationLyricsFixture(t)
	e.mu.Lock()
	e.state.Track = music.Track{URI: migratedLyricsA, Title: "partial"}
	e.mu.Unlock()
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	fallback := &remainingLyricsFallback{}
	s.EnableLyricsFallback(fallback)
	d := remainingLyricsDetails(t, s).Value.(music.LyricsDetails)
	calls, _ := fallback.snapshot()
	if d.State != music.Unavailable || d.Problem == nil || d.Problem.Category != "coverage" || calls != 0 || e.count() != 0 {
		t.Fatalf("coverage=%+v calls=%d native=%d", d, calls, e.count())
	}
}
func TestProductionLyricsNativeSourceTimeoutFallsThroughAndPersists(t *testing.T) {
	s, store, e := newMigrationLyricsFixture(t)
	e.release = make(chan struct{})
	fallback := &remainingLyricsFallback{value: music.Lyrics{TrackURI: migratedLyricsA, Instrumental: true}}
	s.EnableLyricsFallback(fallback)
	d := remainingLyricsDetails(t, s).Value.(music.LyricsDetails)
	calls, _ := fallback.snapshot()
	if d.Source != "lrclib" || calls != 1 {
		t.Fatalf("native timeout fallback: %+v calls=%d", d, calls)
	}
	record, _, err := store.GetLyrics(t.Context(), "a", migratedLyricsA)
	if err != nil || record.Outcome != "transient" || record.Status != 0 || time.Until(record.RetryAt) < 50*time.Second {
		t.Fatalf("native timeout record: %+v %v", record, err)
	}
}
func TestProductionLyricsFallbackTimeoutIsTerminalTransient(t *testing.T) {
	s, store, e := newMigrationLyricsFixture(t)
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	fallback := &remainingLyricsFallback{block: true}
	s.EnableLyricsFallback(fallback)
	d := remainingLyricsDetails(t, s).Value.(music.LyricsDetails)
	calls, _ := fallback.snapshot()
	record, _, err := store.GetSourceLyrics(t.Context(), "a", migratedLyricsA, "lrclib")
	if err != nil || record.Outcome != "transient" || record.Status != 0 {
		t.Fatalf("fallback timeout record: %+v %v", record, err)
	}
	if d.State != music.Unavailable || d.Problem == nil || d.Problem.HTTPStatus != 0 || d.Problem.Provenance != "lrclib" || calls != 1 || e.count() != 0 {
		t.Fatalf("terminal=%+v calls=%d native=%d", d, calls, e.count())
	}
}
func TestProductionLyricsOverallCancellationDoesNotCacheSource(t *testing.T) {
	s, store, e := newMigrationLyricsFixture(t)
	e.entered = make(chan struct{}, 1)
	e.release = make(chan struct{})
	fallback := &remainingLyricsFallback{}
	s.EnableLyricsFallback(fallback)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{}); done <- err }()
	remainingWait(t, e.entered)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not cancel")
	}
	record, found, err := store.GetLyrics(t.Context(), "a", migratedLyricsA)
	calls, _ := fallback.snapshot()
	if err != nil || found || calls != 0 {
		t.Fatalf("cancellation wrote record: %+v found=%v err=%v fallback=%d", record, found, err, calls)
	}
}
func TestProductionLyricsBothSourcesFailTerminal503(t *testing.T) {
	s, store, e := newMigrationLyricsFixture(t)
	retry := time.Now().Add(5 * time.Minute)
	if err := store.PutLyrics(t.Context(), "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: retry}); err != nil {
		t.Fatal(err)
	}
	fallback := &remainingLyricsFallback{failure: &music.LyricsHTTPError{Status: 503}}
	s.EnableLyricsFallback(fallback)
	for i := range 2 {
		r := remainingLyricsDetails(t, s)
		d := r.Value.(music.LyricsDetails)
		calls, _ := fallback.snapshot()
		if r.Updated != nil || d.State != music.Unavailable || d.Problem == nil || d.Problem.HTTPStatus != 503 || d.Problem.Provenance != "lrclib" || calls != 1 || e.count() != 0 {
			t.Fatalf("terminal #%d: %+v fallback=%d native=%d", i, r, calls, e.count())
		}
	}
	record, _, err := store.GetLyrics(t.Context(), "a", migratedLyricsA)
	if err != nil || record.RetryAt.Sub(retry) > time.Millisecond || retry.Sub(record.RetryAt) > time.Millisecond {
		t.Fatalf("native retry changed: %+v %v", record, err)
	}
}

const remainingOtherArtist = "spotify:artist:1111111111111111111111"

type remainingWebAPI struct {
	mu                     sync.Mutex
	albumErr, errorSaved   error
	albums                 []music.SavedItem
	albumCalls, savedCalls int
	beforeReturn           func()
}

func (a *remainingWebAPI) DiscoverArtistAlbumPage(_ context.Context, _, artist string, offset int) (music.AlbumPage, error) {
	a.mu.Lock()
	a.albumCalls++
	failure, items, callback := a.albumErr, append([]music.SavedItem(nil), a.albums...), a.beforeReturn
	a.mu.Unlock()
	if callback != nil {
		callback()
	}
	if failure != nil {
		return music.AlbumPage{}, failure
	}
	return music.AlbumPage{ArtistURI: artist, Scope: "artist-releases-v1", Offset: offset, Albums: items, Complete: true, NextOffset: -1}, nil
}
func (a *remainingWebAPI) DiscoverSaved(context.Context, string, string) ([]music.SavedItem, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.savedCalls++
	return nil, a.errorSaved
}
func (*remainingWebAPI) Close() error { return nil }
func (a *remainingWebAPI) counts() (int, int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.albumCalls, a.savedCalls
}
func remainingAssert429(t *testing.T, err error) {
	t.Helper()
	var h *libraryauth.HTTPError
	if !errors.As(err, &h) || h.Status != 429 || h.RetryAfter <= 0 {
		t.Fatalf("expected live HTTP 429: %v", err)
	}
}
func remainingWebService(t *testing.T, store *library.Store, account string, api *remainingWebAPI) *service.Service {
	t.Helper()
	s := service.New(t.Context(), store, &fixtureEngine{state: music.Playback{Ready: true, Account: account}}, t.TempDir(), account)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := s.EnableSavedLibrary(api); err != nil {
		t.Fatal(err)
	}
	return s
}
func TestWebAPICooldownSharedAcrossArtistsSavedAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webapi.db")
	store, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	api := &remainingWebAPI{albumErr: fmt.Errorf("provider: %w", &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour})}
	s := remainingWebService(t, store, "a", api)
	_, err = s.ArtistAlbums(t.Context(), artistMigrationURI)
	remainingAssert429(t, err)
	status, deadline, found, err := store.RequestState(t.Context(), "a", "spotify-library", "api")
	if err != nil || !found || status != 429 || time.Until(deadline) < 59*time.Minute {
		t.Fatalf("shared state: %d %v %v %v", status, deadline, found, err)
	}
	wantArtist := []music.SavedItem{{ID: "cached-album", ArtistIDs: []string{remainingOtherArtist}}}
	wantSaved := []music.SavedItem{{ID: "cached-artist"}}
	if err := store.PutArtistCatalog(t.Context(), "a", remainingOtherArtist, wantArtist, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSavedCatalog(t.Context(), "a", "artists", wantSaved, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := s.ArtistAlbums(t.Context(), remainingOtherArtist)
	if err != nil || !reflect.DeepEqual(got, wantArtist) {
		t.Fatalf("fresh cache: %v %v", got, err)
	}
	got, err = s.RefreshArtistAlbums(t.Context(), remainingOtherArtist)
	if !reflect.DeepEqual(got, wantArtist) {
		t.Fatalf("forced cache: %v %v", got, err)
	}
	remainingAssert429(t, err)
	s.RetrySavedCollections()
	collections, err := s.SavedCollections(t.Context())
	if err != nil || !reflect.DeepEqual(collections.Artists, wantSaved) {
		t.Fatalf("saved cache: %+v %v", collections, err)
	}
	// Closing joins any pending saved-library refresh before observing provider calls.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	calls, saved := api.counts()
	if calls != 1 || saved != 0 {
		t.Fatalf("API calls while limited: artist=%d saved=%d", calls, saved)
	}
	_, preserved, _, err := store.RequestState(t.Context(), "a", "spotify-library", "api")
	if err != nil || !preserved.Equal(deadline) {
		t.Fatalf("shared deadline changed: %v %v", preserved, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	api2 := &remainingWebAPI{}
	second := remainingWebService(t, store, "a", api2)
	_, err = second.RefreshArtistAlbums(t.Context(), remainingOtherArtist)
	remainingAssert429(t, err)
	second.RetrySavedCollections()
	if _, err := second.SavedCollections(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	calls, saved = api2.counts()
	if calls != 0 || saved != 0 {
		t.Fatalf("reopen bypassed shared limit: artist=%d saved=%d", calls, saved)
	}
	otherAPI := &remainingWebAPI{}
	other := remainingWebService(t, store, "b", otherAPI)
	if _, err := other.ArtistAlbums(t.Context(), remainingOtherArtist); err != nil {
		t.Fatalf("other account blocked: %v", err)
	}
	calls, _ = otherAPI.counts()
	if calls != 1 {
		t.Fatalf("other account calls: %d", calls)
	}
}
func TestWebAPICooldownExpiryAndSingleFlight(t *testing.T) {
	store := newSavedMigrationStore(t)
	api := &remainingWebAPI{}
	s := remainingWebService(t, store, "a", api)
	if err := store.PutRequestState(t.Context(), "a", "spotify-library", "api", 429, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 8)
	ctx := t.Context()
	for range cap(results) {
		go func() { _, err := s.ArtistAlbums(ctx, artistMigrationURI); results <- err }()
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	calls, _ := api.counts()
	if calls != 1 {
		t.Fatalf("expired deadline fetched %d times", calls)
	}
}

type remainingStatusOnly429Error struct{}

func (*remainingStatusOnly429Error) Error() string       { return "status only" }
func (*remainingStatusOnly429Error) HTTPStatusCode() int { return 429 }
func TestWebAPICooldownOnlyGenuineWebAPI429(t *testing.T) {
	for i, tc := range []struct {
		name    string
		failure error
	}{
		{"forbidden", &libraryauth.HTTPError{Status: 403}},
		{"server unavailable", &libraryauth.HTTPError{Status: 503}},
		{"status-only error", &remainingStatusOnly429Error{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newSavedMigrationStore(t)
			api := &remainingWebAPI{albumErr: tc.failure}
			s := remainingWebService(t, store, "a", api)
			_, err := s.ArtistAlbums(t.Context(), artistMigrationURI)
			if err == nil {
				t.Fatalf("case %d: missing provider error", i)
			}
			_, _, found, err := store.RequestState(t.Context(), "a", "spotify-library", "api")
			if err != nil || found {
				t.Fatalf("case %d promoted non-WebAPI429: %v %v", i, found, err)
			}
		})
	}
	t.Run("genuine 429 without retry-after", func(t *testing.T) {
		store := newSavedMigrationStore(t)
		api := &remainingWebAPI{albumErr: &libraryauth.HTTPError{Status: 429}}
		s := remainingWebService(t, store, "a", api)
		_, err := s.ArtistAlbums(t.Context(), artistMigrationURI)
		var providerErr *libraryauth.HTTPError
		if !errors.As(err, &providerErr) || providerErr.Status != 429 {
			t.Fatalf("provider 429: %v", err)
		}
		_, deadline, found, err := store.RequestState(t.Context(), "a", "spotify-library", "api")
		if err != nil || !found || time.Until(deadline) < 50*time.Second {
			t.Fatalf("fallback deadline: %v found=%v err=%v", deadline, found, err)
		}
		_, err = s.RefreshArtistAlbums(t.Context(), remainingOtherArtist)
		remainingAssert429(t, err)
		calls, _ := api.counts()
		if calls != 1 {
			t.Fatalf("shared cooldown fetched %d times", calls)
		}
	})
}
func TestWebAPICooldownSQLFailurePreservesProvider429(t *testing.T) {
	store := newSavedMigrationStore(t)
	denial := &libraryauth.HTTPError{Status: 429, RetryAfter: time.Hour}
	closed := make(chan error, 1)
	api := &remainingWebAPI{albumErr: denial, beforeReturn: func() { closed <- store.Close() }}
	s := remainingWebService(t, store, "a", api)
	_, err := s.Get(t.Context(), music.ARTIST, artistMigrationURI, music.Query{Parts: music.ArtistAlbumsPart, Policy: music.Revalidate})
	if closeErr := <-closed; closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, denial) || !strings.Contains(err.Error(), "write Web API cooldown") {
		t.Fatalf("provider error lost on SQL failure: %v", err)
	}
}
