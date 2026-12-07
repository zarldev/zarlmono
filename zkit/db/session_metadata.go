package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zarldev/zarlmono/zkit/db/gen"
)

// ErrSessionMetadataConflict means the workspace session no longer matches the observed field.
var ErrSessionMetadataConflict = errors.New("session metadata changed or disappeared")

// SessionLabel captures both the text and whether it was explicitly named.
type SessionLabel struct {
	Text   string
	Manual bool
}

// RenameSessionIfUnchanged renames the workspace session only if its label still matches observed.
func (s *Store) RenameSessionIfUnchanged(ctx context.Context, workspace, id string, observed SessionLabel, label string) error {
	n, err := s.q.RenameSessionIfUnchanged(ctx, gen.RenameSessionIfUnchangedParams{
		Workspace: workspace, ID: id, NewLabel: label, OldLabel: observed.Text, OldManual: boolToInt64(observed.Manual),
	})
	if err != nil {
		return fmt.Errorf("rename workspace session: %w", err)
	}
	if n == 0 {
		return ErrSessionMetadataConflict
	}
	return nil
}

// SessionPin captures the pin flag and its ordering timestamp.
type SessionPin struct {
	Pinned bool
	At     time.Time
}

// ToggleSessionPinIfUnchanged toggles a workspace session's observed pin state. A new pin uses at for ordering.
func (s *Store) ToggleSessionPinIfUnchanged(ctx context.Context, workspace, id string, observed SessionPin, at time.Time) error {
	var oldTime int64
	if !observed.At.IsZero() {
		oldTime = observed.At.Unix()
	}
	var newTime sql.NullInt64
	if !observed.Pinned {
		newTime = sql.NullInt64{Int64: at.Unix(), Valid: true}
	}
	n, err := s.q.SetSessionPinIfUnchanged(ctx, gen.SetSessionPinIfUnchangedParams{
		Workspace: workspace, ID: id, OldPin: boolToInt64(observed.Pinned), OldTime: oldTime,
		NewPin: boolToInt64(!observed.Pinned), NewTime: newTime,
	})
	if err != nil {
		return fmt.Errorf("toggle workspace session pin: %w", err)
	}
	if n == 0 {
		return ErrSessionMetadataConflict
	}
	return nil
}
