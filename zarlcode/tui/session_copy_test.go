package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zarlcode/rewind"
	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zarlcode/tui"
	"github.com/zarldev/zarlmono/zkit/agent/runner/runnertest"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/db"
)

func seedPickerConversation(t *testing.T, store *db.Store, source string, exact bool) db.SessionResumeState {
	t.Helper()
	ctx := t.Context()
	thread := reduceRecoveryThread(t, transcript.UserSubmitted{Text: "chosen history"})
	if !exact {
		thread = reduceRecoveryThread(t, transcript.UserSubmitted{Text: "chosen history"}, transcript.AssistantDelta{TurnID: "interrupted", Delta: "partial"})
	}
	messages := []llm.Message{{Role: llm.RoleUser, Parts: []llm.ContentPart{llm.TextPart("chosen history")}}}
	record := db.SessionRecord{
		ID: "original", Workspace: source, Label: "Selected conversation", LabelManual: true,
		Provider: "openai", Model: "old-model", MessageCount: thread.MessageCount(),
		DiffBodiesJSON: []byte(`{"marker":"old diff"}`), LastUsageJSON: []byte(`{"old":true}`),
		PlanJSON:           []byte(`{"steps":[]}`),
		MCPActivationsJSON: []byte(`{"version":1,"tools":[{"connection":"absent","name":"read_remote","definition_hash":"v1:` + strings.Repeat("a", 64) + `"}]}`),
	}
	var err error
	if exact {
		record.ContextJSON, err = rewind.EncodeResume(thread.Revision(), messages, rewind.Target{Provider: record.Provider, Model: record.Model}, "settled", 1, rewind.InitialContinuation{})
	} else {
		record.ContextJSON, err = rewind.EncodeLegacyContext(messages)
	}
	if err != nil {
		t.Fatal(err)
	}
	update, err := engine.TranscriptUpdate(record, 0, thread)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CommitCompletedTurn(ctx, record, update); err != nil {
		t.Fatal(err)
	}
	state, err := store.GetSessionResumeState(ctx, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.PrepareSavedSession(state, record.ID, source); err != nil {
		t.Fatal(err)
	}
	return state
}

func pickForeignConversation(t *testing.T, ui *tui.UI) {
	t.Helper()
	ui.ActivateIntro(t.Context())
	ui.Update(tea.WindowSizeMsg{Width: 400, Height: 45})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	ui.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	ui.Update(tea.PasteMsg{Content: "Selected conversation"})
	ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
}

func TestSessionPickerCopiesSelectedHistoryIntoLaunchWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name  string
		exact bool
	}{
		{"interrupted ordinary session", false},
		{"exact session", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkPickerConversationCopy(t, tc.exact)
		})
	}
}

func checkPickerConversationCopy(t *testing.T, exact bool) {
	t.Helper()
	ctx := t.Context()
	client := runnertest.NewClient([][]llm.CompletionChunk{
		{runnertest.ChunkToolCall("marker", "program", `{"script":"emit(call('read', {'path':'marker'})['data'])"}`)},
		{runnertest.ChunkText("done")},
	})
	f := newLiveBashFixture(t, tieredLiveProvider{client: client, check: func(llm.CompletionRequest) {}})
	f.ui.SetProviderContext(engine.ProviderSpec{}, f.live.RunTarget().Spec)
	source, dest := t.TempDir(), f.ws.Root()
	for root, marker := range map[string]string{source: "source", dest: "destination"} {
		if err := os.WriteFile(filepath.Join(root, "marker"), []byte(marker), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := seedPickerConversation(t, f.store, source, exact)
	if err := f.store.SaveActiveSession(ctx, db.SessionRecord{ID: "other", Workspace: source, Label: "Not chosen", PendingJSON: []byte(`{"text":"different"}`)}); err != nil {
		t.Fatal(err)
	}
	pickForeignConversation(t, f.ui)
	id := f.ui.SessionIdentity()
	copyState, err := f.store.GetSessionResumeState(ctx, id)
	if err != nil {
		t.Fatalf("copy %q: %v: %s", id, err, ansi.Strip(f.ui.View().Content))
	}
	r := copyState.Session
	if id == before.Session.ID || r.Workspace != dest || r.Label != before.Session.Label || !r.LabelManual || r.Model != "scripted-model" || r.Pinned || copyState.Branch != nil {
		t.Fatalf("wrong copy identity: %q %q %q %q", id, r.Workspace, r.Label, r.Model)
	}
	if string(r.DiffBodiesJSON) != "{}" || string(r.PlanJSON) != "null" || string(r.LastUsageJSON) != "null" || len(r.MCPActivationsJSON) != 0 {
		t.Fatal("workspace state leaked into the copy")
	}
	prepared, err := engine.PrepareSavedSession(copyState, id, dest)
	if err != nil {
		t.Fatalf("immediate restart of copy: %v", err)
	}
	if snapshot := prepared.Snapshot(); snapshot.ExactHead != nil || len(snapshot.Context) != 1 || snapshot.RecoveryNeeded {
		t.Fatal("copy did not preserve ordinary conversation context")
	}
	if !exact && copyState.Transcript.Revision <= before.Transcript.Revision {
		t.Fatal("interrupted history was not recovered on the copy")
	}
	if active, err := f.store.GetSettingExact(ctx, dest, prefs.KeyActiveSession); err != nil || active != id {
		t.Fatalf("destination not selected at copy time: %q, %v", active, err)
	}
	if entries := f.ui.CanonicalThread().Entries(); len(entries) == 0 || entries[0].Payload.Text != "chosen history" || len(f.live.ContextSnapshot()) != 1 {
		t.Fatal("selected transcript or model context missing")
	}
	if err := f.ui.SaveSession(ctx); err != nil {
		t.Fatalf("save against committed copy version: %v", err)
	}
	cmd := f.ui.Submit("check marker")
	if cmd == nil {
		t.Fatal("missing turn")
	}
	driveLiveBashCommand(f.ui, cmd)
	commands := f.applyEvents()
	if len(commands) > 0 {
		driveLiveBashCommand(f.ui, commands[len(commands)-1])
	}
	var result string
	for _, message := range f.live.ContextSnapshot() {
		if message.Role == llm.RoleTool && message.ToolCallID == "marker" {
			result = message.Content
		}
	}
	if !strings.Contains(result, "destination") {
		t.Fatalf("relative tool result %q, calls=%d", result, client.CallCount())
	}
	if err := f.ui.FlushSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
	reopened := tui.New()
	reopened.SetSettings(engine.NewSettings(f.store, nil, nil, dest))
	if err := reopened.ResumeLatestSavedSession(ctx); err != nil {
		t.Fatal(err)
	}
	if entries := reopened.CanonicalThread().Entries(); reopened.SessionIdentity() != id || len(entries) < 2 || entries[0].Payload.Text != "chosen history" {
		t.Fatal("destination did not resume the extended conversation")
	}
	after, err := f.store.GetSessionResumeState(ctx, before.Session.ID)
	if err != nil || after.ContentVersion != before.ContentVersion || after.Transcript.Checksum != before.Transcript.Checksum {
		t.Fatalf("source changed: %v", err)
	}
	if active, err := f.store.GetSettingExact(ctx, source, prefs.KeyActiveSession); err != nil || active != "other" {
		t.Fatalf("source selection %q: %v", active, err)
	}
}

func TestSessionPickerCopiesDraftWithoutTranscript(t *testing.T) {
	f := newBeforeFixture(t)
	ctx := t.Context()
	if err := f.store.SaveActiveSession(ctx, db.SessionRecord{ID: "original", Workspace: t.TempDir(), PendingJSON: []byte(`{"text":"unfinished"}`)}); err != nil {
		t.Fatal(err)
	}
	f.ui.ActivateIntro(ctx)
	f.ui.Update(tea.WindowSizeMsg{Width: 200, Height: 45})
	f.ui.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	f.ui.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	id := f.ui.SessionIdentity()
	if id == "original" || f.ui.ComposerText() != "unfinished" {
		t.Fatalf("draft %q in session %q: %s", f.ui.ComposerText(), id, ansi.Strip(f.ui.View().Content))
	}
	if err := f.ui.FlushSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
	state, err := f.store.GetSessionResumeState(ctx, id)
	if err != nil || state.Session.Workspace != f.ws.Root() || !state.Session.HasDraft || state.Transcript != nil {
		t.Fatalf("draft-only copy: %v", err)
	}
}

func TestSessionPickerCopiesRewindChild(t *testing.T) {
	ctx := t.Context()
	source, childID, _ := initialRewindChild(t)
	if err := source.store.RenameSession(ctx, childID, "Selected conversation"); err != nil {
		t.Fatal(err)
	}
	before, err := source.store.GetSessionResumeState(ctx, childID)
	if err != nil || before.Branch == nil {
		t.Fatalf("source branch: %v", err)
	}
	dest := newBeforeFixture(t)
	settings := engine.NewSettings(source.store, nil, nil, dest.ws.Root())
	settings.Registry = nil
	dest.ui.SetSettings(settings)
	dest.ui.SetProviderContext(engine.ProviderSpec{}, dest.live.RunTarget().Spec)
	pickForeignConversation(t, dest.ui)
	id := dest.ui.SessionIdentity()
	if id == "" || id == childID || dest.ui.ComposerText() != "first" {
		t.Fatalf("copy did not restore the selected branch draft: %s", ansi.Strip(dest.ui.View().Content))
	}
	copyState, err := source.store.GetSessionResumeState(ctx, id)
	if err != nil || copyState.Branch != nil || copyState.Session.Workspace != dest.ws.Root() {
		t.Fatalf("destination inherited branch ownership: %v", err)
	}
	reopened := tui.New()
	reopened.SetSettings(settings)
	reopened.SetLiveRunner(dest.live)
	reopened.SetLiveEventSink(dest.sink)
	reopened.SetProviderContext(engine.ProviderSpec{}, dest.live.RunTarget().Spec)
	if err := reopened.ResumeLatestSavedSession(ctx); err != nil {
		t.Fatal(err)
	}
	if reopened.SessionIdentity() != id || reopened.ComposerText() != "first" {
		t.Fatal("restart lost the copied branch or draft")
	}
	dest.ui = reopened
	dest.provider.check = func(context.Context) {}
	settleRewindTurn(t, dest, "continue in the new workspace")
	if err := reopened.FlushSessionPersistence(ctx); err != nil {
		t.Fatal(err)
	}
	settled, err := source.store.GetSessionResumeState(ctx, id)
	if err != nil || settled.Branch != nil || settled.Transcript == nil || settled.Transcript.Revision <= copyState.Transcript.Revision {
		t.Fatalf("copy did not advance independently: %v", err)
	}
	if _, err := engine.PrepareSavedSession(settled, id, dest.ws.Root()); err != nil {
		t.Fatalf("resume after first destination turn: %v", err)
	}
	after, err := source.store.GetSessionResumeState(ctx, childID)
	if err != nil || after.Branch == nil || after.ContentVersion != before.ContentVersion || after.Transcript.Checksum != before.Transcript.Checksum {
		t.Fatalf("copy changed source branch: %v", err)
	}
}

func TestSessionPickerRejectsLossyExactCopy(t *testing.T) {
	ctx := t.Context()
	f := newBeforeFixture(t)
	state := seedPickerConversation(t, f.store, t.TempDir(), true)
	record := state.Session
	record.Model = "gpt-5.6"
	messages := []llm.Message{{Role: llm.RoleAssistant, Content: "answer", ContentOutputIndex: llm.OutputPosition(0)}}
	var err error
	record.ContextJSON, err = rewind.EncodeResume(state.Transcript.Revision, messages, rewind.Target{Provider: record.Provider, Model: record.Model}, "settled", 1, rewind.InitialContinuation{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveSession(ctx, record); err != nil {
		t.Fatal(err)
	}
	pickForeignConversation(t, f.ui)
	if out := ansi.Strip(f.ui.View().Content); !strings.Contains(out, "requires an OpenAI Responses model") {
		t.Fatalf("missing incompatible route guidance: %s", out)
	}
	if rows, err := f.store.ListSessions(ctx, f.ws.Root()); err != nil || len(rows) != 0 {
		t.Fatalf("incompatible copy persisted: %v", err)
	}
}

func TestSessionPickerCopyFailureKeepsPriorSelection(t *testing.T) {
	for _, tc := range []struct {
		name    string
		exact   bool
		message string
	}{
		{"mismatched exact target", true, "copy session:"},
		{"write rollback", false, "blocked selection"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBeforeFixture(t)
			ctx := t.Context()
			state := seedPickerConversation(t, f.store, t.TempDir(), tc.exact)
			if tc.exact {
				state.Session.Model = "not-the-encoded-model"
				if err := f.store.SaveSession(ctx, state.Session); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.store.SaveActiveSession(ctx, db.SessionRecord{ID: "prior", Workspace: f.ws.Root(), PendingJSON: []byte(`{"text":"prior"}`)}); err != nil {
				t.Fatal(err)
			}
			if !tc.exact {
				if _, err := f.store.DB().ExecContext(ctx, `CREATE TRIGGER reject_selection BEFORE INSERT ON settings BEGIN SELECT RAISE(ABORT, 'blocked selection'); END`); err != nil {
					t.Fatal(err)
				}
			}
			id := f.ui.SessionIdentity()
			pickForeignConversation(t, f.ui)
			if out := ansi.Strip(f.ui.View().Content); !strings.Contains(out, tc.message) || f.ui.SessionIdentity() != id || len(f.live.ContextSnapshot()) != 0 {
				t.Fatalf("copy failure not isolated: %s", out)
			}
			if rows, err := f.store.ListSessions(ctx, f.ws.Root()); err != nil || len(rows) != 1 || rows[0].ID != "prior" {
				t.Fatalf("partial destination: %d rows, %v", len(rows), err)
			}
			if active, err := f.store.GetSettingExact(ctx, f.ws.Root(), prefs.KeyActiveSession); err != nil || active != "prior" {
				t.Fatalf("destination selection %q: %v", active, err)
			}
		})
	}
}
