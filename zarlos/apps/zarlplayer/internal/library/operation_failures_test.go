package library_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
)

func TestOperationFailureDeadlineSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	s, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	key := "account|lyrics|spotify:track:abc"
	retry := time.Now().Add(time.Minute).UTC().Truncate(time.Nanosecond)
	if err := s.PutOperationFailure(ctx, key, retry); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, found, err := s.OperationFailure(ctx, key)
	if err != nil || !found || !got.Equal(retry) {
		t.Fatalf("deadline %v %v %v", got, found, err)
	}
	if _, found, err := s.OperationFailure(ctx, "other|lyrics|spotify:track:abc"); err != nil || found {
		t.Fatalf("cross-account failure %v %v", found, err)
	}
	if err := s.ClearOperationFailure(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.OperationFailure(ctx, key); err != nil || found {
		t.Fatalf("clear %v %v", found, err)
	}
}
