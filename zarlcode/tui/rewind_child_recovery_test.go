package tui_test

import (
	"context"
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestFailedRewindBranchPreservesSourceWriteReceipt(t *testing.T) {
	f := newBeforeFixture(t)
	settings := engine.NewSettings(f.store, nil, nil, f.ws.Root())
	settings.Registry = nil // reuse the fixture provider without rebuilding credentials
	f.ui.SetSettings(settings)
	f.provider.check = func(context.Context) {}
	settleRewindTurn(t, f, "seed")
	sourceID := f.ui.SessionIdentity()
	f.ui.Update(tea.PasteMsg{Content: "unsaved source draft"})
	previewRewindPrompt(f, 1)
	original, err := f.store.SessionVersion(t.Context(), sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetSetting(t.Context(), f.ws.Root(), "active_session", "other-selection"); err != nil {
		t.Fatal(err)
	}
	f.ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if _, err := f.store.GetSessionBranch(t.Context(), "other-selection"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unexpected branch: %v", err)
	}
	preserved, err := f.store.SessionVersion(t.Context(), sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if preserved == original {
		t.Fatal("failed branch did not first preserve the source")
	}
	if f.ui.SessionIdentity() != sourceID {
		t.Fatal("failed branch changed the selected session")
	}
	if err := f.store.SetSetting(t.Context(), f.ws.Root(), "active_session", sourceID); err != nil {
		t.Fatal(err)
	}
	if err := f.ui.SaveSession(t.Context()); err != nil {
		t.Fatalf("source save conflicted with its own preservation: %v (version %v)", err, preserved)
	}
	if _, err := f.store.GetSessionResumeState(t.Context(), sourceID); err != nil {
		t.Fatal(err)
	}
}
