package session_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func renameFixture(t *testing.T) session.Launch {
	t.Helper()
	cfg := setup(t, func(context.Context, llm.CompletionRequest) llm.CompletionStream {
		return func(yield func(llm.CompletionChunk, error) bool) {
			yield(llm.CompletionChunk{Content: "fixture answer"}, nil)
		}
	})
	store, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	cfg.Store = store
	return cfg
}

func sendRenameFixtureTurn(t *testing.T, th *session.Thread, cfg session.Launch, prompt string) {
	t.Helper()
	if !th.Send(t.Context(), cfg, prompt) {
		t.Fatalf("send %q: turn not admitted", prompt)
	}
	settle(t, th)
	if th.Status() != "ready" {
		t.Fatalf("send %q: thread status = %q", prompt, th.Status())
	}
}

func renameFixtureState(t *testing.T, cfg session.Launch, id string) db.SessionResumeState {
	t.Helper()
	if id == "" {
		t.Fatal("expected a saved session ID")
	}
	state, err := cfg.Store.GetSessionResumeState(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if state.Transcript == nil {
		t.Fatal("expected a persisted transcript")
	}
	return state
}

func assertManualName(t *testing.T, state db.SessionResumeState, want string) {
	t.Helper()
	if state.Session.Label != want || !state.Session.LabelManual {
		t.Fatalf("stored label = %q (manual: %t), want %q (manual)", state.Session.Label, state.Session.LabelManual, want)
	}
}

func assertSameConversation(t *testing.T, before, after db.SessionResumeState) {
	t.Helper()
	if before.Transcript.Revision != after.Transcript.Revision || before.Transcript.Checksum != after.Transcript.Checksum ||
		!before.Transcript.UpdatedAt.Equal(after.Transcript.UpdatedAt) || !before.Session.UpdatedAt.Equal(after.Session.UpdatedAt) ||
		before.Session.MessageCount != after.Session.MessageCount || !bytes.Equal(before.Session.ContextJSON, after.Session.ContextJSON) {
		t.Fatal("rename changed the saved conversation or its timestamps")
	}
}

func TestRenameUnsavedSessionPersistsOnFirstSave(t *testing.T) {
	cfg := renameFixture(t)
	transient := cfg
	transient.Store = nil
	var th session.Thread
	t.Cleanup(th.Close)
	if err := th.Rename(t.Context(), transient, "Before any turns"); err != nil {
		t.Fatal(err)
	}
	sendRenameFixtureTurn(t, &th, transient, "A transient turn")
	if th.SavedID() != "" {
		t.Fatal("transient session unexpectedly has a saved ID")
	}
	rows, err := cfg.Store.ListSessionSummaries(t.Context(), cfg.Root)
	if err != nil || len(rows) != 0 {
		t.Fatalf("transient rename created %d saved sessions, error = %v", len(rows), err)
	}
	sendRenameFixtureTurn(t, &th, cfg, "The first saved turn")
	assertManualName(t, renameFixtureState(t, cfg, th.SavedID()), "Before any turns")
}

func TestRenameSavedSessionRetainsOwnership(t *testing.T) {
	cfg := renameFixture(t)
	var th session.Thread
	t.Cleanup(th.Close)
	sendRenameFixtureTurn(t, &th, cfg, "First turn")
	id := th.SavedID()
	before := renameFixtureState(t, cfg, id)
	visible := th.Len()
	if err := th.Rename(t.Context(), cfg, "Chosen name"); err != nil {
		t.Fatal(err)
	}
	after := renameFixtureState(t, cfg, id)
	assertManualName(t, after, "Chosen name")
	assertSameConversation(t, before, after)
	if th.Len() != visible || th.SavedID() != id {
		t.Fatal("rename changed the open transcript or its saved ID")
	}

	sendRenameFixtureTurn(t, &th, cfg, "Continue after rename")
	saved := renameFixtureState(t, cfg, id)
	assertManualName(t, saved, "Chosen name")
	if th.SavedID() != id || saved.Transcript.Revision <= after.Transcript.Revision {
		t.Fatal("follow-up did not persist on the renamed session")
	}

	if err := cfg.Store.RenameSession(t.Context(), id, "External name"); err != nil {
		t.Fatal(err)
	}
	concurrent := renameFixtureState(t, cfg, id)
	if err := th.Rename(t.Context(), cfg, "Stale name"); !errors.Is(err, db.ErrCheckpointConflict) {
		t.Fatalf("stale owned rename error = %v, want %v", err, db.ErrCheckpointConflict)
	}
	sendRenameFixtureTurn(t, &th, cfg, "Do not overwrite the concurrent edit")
	if got := renameFixtureState(t, cfg, id); got.ContentVersion != concurrent.ContentVersion || got.Transcript.Revision != concurrent.Transcript.Revision {
		t.Fatal("stale rename or later turn changed the concurrent record")
	}
}

func TestRenameResumedSourceRetainsFreshContinuation(t *testing.T) {
	cfg := renameFixture(t)
	var original session.Thread
	t.Cleanup(original.Close)
	sendRenameFixtureTurn(t, &original, cfg, "Source turn")
	id := original.SavedID()
	original.Close()
	if err := cfg.Store.RenameSession(t.Context(), id, strings.Repeat("原", 80)+"  original"); err != nil {
		t.Fatal(err)
	}
	before := renameFixtureState(t, cfg, id)
	resumed, _, err := session.Resume(t.Context(), cfg, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(resumed.Close)
	for _, name := range []string{"Source rename", "Source rename again"} {
		if err := resumed.Rename(t.Context(), cfg, name); err != nil {
			t.Fatalf("rename source to %q: %v", name, err)
		}
		after := renameFixtureState(t, cfg, id)
		assertManualName(t, after, name)
		assertSameConversation(t, before, after)
		if resumed.SavedID() != "" {
			t.Fatal("source rename must not create a continuation")
		}
	}
	source := renameFixtureState(t, cfg, id)
	sendRenameFixtureTurn(t, &resumed, cfg, "Build a continuation")
	continuation := resumed.SavedID()
	if continuation == id {
		t.Fatal("follow-up overwrote its source")
	}
	assertManualName(t, renameFixtureState(t, cfg, continuation), "Source rename again")
	if err := resumed.Rename(t.Context(), cfg, "Continuation name"); err != nil {
		t.Fatal(err)
	}
	assertManualName(t, renameFixtureState(t, cfg, continuation), "Continuation name")
	unchanged := renameFixtureState(t, cfg, id)
	if unchanged.ContentVersion != source.ContentVersion {
		t.Fatal("follow-up or continuation rename changed the source record")
	}
	assertSameConversation(t, source, unchanged)
}

func TestRenameResumedSourceRejectsStaleLabel(t *testing.T) {
	cfg := renameFixture(t)
	var original session.Thread
	t.Cleanup(original.Close)
	sendRenameFixtureTurn(t, &original, cfg, "Original automatic name")
	id := original.SavedID()
	original.Close()
	before := renameFixtureState(t, cfg, id)
	resumed, _, err := session.Resume(t.Context(), cfg, id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(resumed.Close)
	// Another client chose the same text explicitly, changing only LabelManual.
	if err := cfg.Store.RenameSession(t.Context(), id, before.Session.Label); err != nil {
		t.Fatal(err)
	}
	if err := resumed.Rename(t.Context(), cfg, "Stale name"); !errors.Is(err, db.ErrSessionMetadataConflict) {
		t.Fatalf("stale source rename error = %v, want %v", err, db.ErrSessionMetadataConflict)
	}
	assertManualName(t, renameFixtureState(t, cfg, id), before.Session.Label)
	sendRenameFixtureTurn(t, &resumed, cfg, "Continue after rejected rename")
	followUp := renameFixtureState(t, cfg, resumed.SavedID())
	if followUp.Session.ID == id || followUp.Session.Label != before.Session.Label || followUp.Session.LabelManual {
		t.Fatal("stale rename affected the continuation")
	}
}

func TestRenameSessionRejectsBusyAndCanceled(t *testing.T) {
	cfg := renameFixture(t)
	var th session.Thread
	t.Cleanup(th.Close)
	if !th.Send(t.Context(), cfg, "First turn") {
		t.Fatal("turn not admitted")
	}
	if err := th.Rename(t.Context(), cfg, "Busy name"); !errors.Is(err, session.ErrRenameBusy) {
		t.Fatalf("busy rename error = %v, want %v", err, session.ErrRenameBusy)
	}
	settle(t, &th)
	id := th.SavedID()
	before := renameFixtureState(t, cfg, id)
	if before.Session.Label != "First turn" || before.Session.LabelManual {
		t.Fatal("busy rename changed the initial saved label")
	}

	// Reserve the sole writer connection until after the rename deadline.
	conn, err := cfg.Store.DB().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := th.Rename(ctx, cfg, "Timed-out name"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked rename error = %v, want %v", err, context.DeadlineExceeded)
	}
	if got := renameFixtureState(t, cfg, id); got.ContentVersion != before.ContentVersion {
		t.Fatal("timed-out rename changed the saved record")
	}
}
