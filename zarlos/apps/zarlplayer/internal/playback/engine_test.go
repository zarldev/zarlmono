package playback_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/playback"
)

func TestCredentials(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	secret := []byte("example credential bytes must not appear in file")
	original := playback.SessionCredentials{Username: "authenticated-user", Data: secret, DeviceID: "a-device"}
	store := playback.NewLegacyCredentialStore(dir)
	if err := store.Save("correct horse battery staple", original); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "session.enc"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, secret) || bytes.Contains(raw, []byte(original.Username)) {
		t.Fatal("plaintext credential persisted")
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("directory permissions: %v, %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(dir, "session.enc")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("file permissions: %v, %v", info, err)
	}
	restored, err := store.Load("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if restored.Username != original.Username || !bytes.Equal(restored.Data, secret) {
		t.Fatal("roundtrip mismatch")
	}
	if _, err = store.Load("wrong password"); err == nil {
		t.Fatal("wrong password accepted")
	}
	var record map[string]json.RawMessage
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	record["account"] = json.RawMessage(`"another user"`)
	altered, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "session.enc"), altered, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Load("correct horse battery staple"); err == nil {
		t.Fatal("wrong account accepted")
	}
}
func TestIdleLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "unused")
	e := playback.New(dir)
	ctx := t.Context()
	if e.Snapshot().Ready {
		t.Fatal("New connected")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("New wrote to disk")
	}
	if err := e.SetVolume(ctx, -1); err == nil {
		t.Fatal("negative volume accepted")
	}
	if err := e.SetVolume(ctx, 101); err == nil {
		t.Fatal("excessive volume accepted")
	}
	if err := e.Seek(ctx, -1); err == nil {
		t.Fatal("negative seek accepted")
	}
	if err := e.Play(ctx, music.Track{URI: "bad"}); err == nil {
		t.Fatal("invalid URI accepted")
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.Connect(ctx, "pass", nil); err == nil {
		t.Fatal("closed engine connected")
	}
}
func TestSnapshotConcurrency(t *testing.T) {
	e := playback.New(t.TempDir())
	ctx := t.Context()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				_ = e.Snapshot()
				_ = e.SetVolume(ctx, 50)
			}
		}()
	}
	wg.Add(1)
	go func() { defer wg.Done(); _ = e.Close() }()
	wg.Wait()
}

func TestTemporaryCredentialCleanupDoesNotWipeNativeSession(t *testing.T) {
	native := []byte("fake native reusable authentication data")
	before := append([]byte(nil), native...)
	captured := playback.CaptureSessionCredentials("test-account", native, "test-device")
	if !bytes.Equal(captured.Data, before) {
		t.Fatal("persistence copy changed data")
	}
	clear(captured.Data)
	if !bytes.Equal(native, before) {
		t.Fatal("temporary cleanup wiped borrowed live session credentials")
	}
}
