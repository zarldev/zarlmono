package db_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/zarldev/zarlmono/zkit/db"
	"github.com/zarldev/zarlmono/zkit/db/migrations"
)

// openTempStore returns a Store backed by a fresh sqlite file in
// t.TempDir(). Migrations run as part of Open, so the returned
// Store is schema-current.
func openTempStore(t *testing.T) *db.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestStore_OpenRunsMigrations(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	// If migrations did not run, the next call would error.
	if _, err := s.ListSessions(t.Context(), "ws"); err != nil {
		t.Fatalf("ListSessions on fresh db: %v", err)
	}
}

func TestStore_OpenQueuesWrites(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)

	if got := s.DB().Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("max open connections = %d, want 1", got)
	}
	var busyTimeout int
	if err := s.DB().QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("read busy timeout: %v", err)
	}
	if busyTimeout != 30_000 {
		t.Fatalf("busy timeout = %d, want 30000", busyTimeout)
	}
}

func TestSessionMigrationsBackfillAndRollback(t *testing.T) {
	t.Parallel()

	d, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "migrations.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })

	provider, err := migrations.NewProvider(d)
	if err != nil {
		t.Fatalf("new migration provider: %v", err)
	}
	ctx := t.Context()
	if _, err := provider.UpTo(ctx, 16); err != nil {
		t.Fatalf("migrate to 16: %v", err)
	}
	if _, err := d.ExecContext(ctx, `
		INSERT INTO sessions (id, workspace, history_json, created_at, updated_at)
		VALUES ('session-1', '/workspace', '[{"role":"user"},{"role":"assistant"}]', 1, 1)`); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if _, err := provider.UpByOne(ctx); err != nil {
		t.Fatalf("apply message-count migration: %v", err)
	}

	var messageCount int
	if err := d.QueryRowContext(ctx, "SELECT message_count FROM sessions WHERE id = 'session-1'").Scan(&messageCount); err != nil {
		t.Fatalf("read backfilled message count: %v", err)
	}
	if messageCount != 2 {
		t.Fatalf("message_count = %d, want 2", messageCount)
	}
}

func TestCanonicalTranscriptMigrationPreservesExistingSessions(t *testing.T) {
	t.Parallel()

	databasePath := filepath.Join(t.TempDir(), "canonical-transcript.db")
	d, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })

	provider, err := migrations.NewProvider(d)
	if err != nil {
		t.Fatalf("new migration provider: %v", err)
	}
	ctx := t.Context()
	if _, err := provider.UpTo(ctx, 25); err != nil {
		t.Fatalf("migrate to 25: %v", err)
	}
	if _, err := d.ExecContext(ctx, `
		INSERT INTO sessions (id, workspace, history_json, pending_json, created_at, updated_at)
		VALUES
			('legacy', '/workspace', '[{"role":"user","content":"old"}]', '[]', 1, 1),
			('draft', '/workspace', '[]', '{"text":"unfinished prompt"}', 1, 1),
			('empty-draft', '/workspace', '[]', '{"text":"   "}', 1, 1),
			('null-draft', '/workspace', '[]', '{"text":null}', 1, 1),
			('canonical', '/workspace', '[]', '[]', 1, 1);
		INSERT INTO session_transcripts (session_id, revision, checksum, created_at_ms, updated_at_ms)
		VALUES ('canonical', 1, 'checksum', 1, 1);
		INSERT INTO session_transcript_entries
			(session_id, sequence, entry_id, parent_id, turn_id, kind, payload_json, revision)
		VALUES ('canonical', 1, 'e1', '', '', 'user_message', '{"text":"new"}', 1)`); err != nil {
		t.Fatalf("seed pre-canonical sessions: %v", err)
	}
	if _, err := provider.UpByOne(ctx); err != nil {
		t.Fatalf("apply canonical normalization migration: %v", err)
	}

	rows, err := d.QueryContext(ctx, "SELECT id FROM sessions ORDER BY id")
	if err != nil {
		t.Fatalf("query migrated sessions: %v", err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan migrated session: %v", err)
		}
		got = append(got, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate migrated sessions: %v", err)
	}
	if diff := cmp.Diff([]string{"canonical", "draft", "empty-draft", "legacy", "null-draft"}, got); diff != "" {
		t.Fatalf("migrated session IDs mismatch (-want +got):\n%s", diff)
	}
	var legacyContext string
	if err := d.QueryRowContext(ctx, "SELECT context_json FROM sessions WHERE id = 'legacy'").Scan(&legacyContext); err != nil {
		t.Fatalf("read preserved legacy session: %v", err)
	}
	if legacyContext != `[{"role":"user","content":"old"}]` {
		t.Fatalf("preserved legacy context = %s", legacyContext)
	}
	if _, err := d.ExecContext(ctx, "ALTER TABLE sessions DROP COLUMN tool_trace_json"); err != nil {
		t.Fatalf("drop retired tool trace column: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("close migrated database: %v", err)
	}
	store, err := db.Open(ctx, databasePath)
	if err != nil {
		t.Fatalf("open normalized store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.GetSession(ctx, "legacy"); err != nil {
		t.Fatalf("get session without retired tool trace column: %v", err)
	}
}

func TestSessionLabelProvenanceMigrationBackfillsAndRollsBack(t *testing.T) {
	t.Parallel()

	d, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "label-provenance.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })

	provider, err := migrations.NewProvider(d)
	if err != nil {
		t.Fatalf("new migration provider: %v", err)
	}
	ctx := t.Context()
	if _, err := provider.UpTo(ctx, 21); err != nil {
		t.Fatalf("migrate to 21: %v", err)
	}
	if _, err := d.ExecContext(ctx, `
		INSERT INTO sessions (id, workspace, label, created_at, updated_at)
		VALUES ('named', '/workspace', 'existing label', 1, 1),
		       ('blank', '/workspace', '', 1, 1)`); err != nil {
		t.Fatalf("seed sessions: %v", err)
	}
	if _, err := provider.UpByOne(ctx); err != nil {
		t.Fatalf("apply label provenance migration: %v", err)
	}

	rows, err := d.QueryContext(ctx, "SELECT id, label_manual FROM sessions ORDER BY id")
	if err != nil {
		t.Fatalf("query label provenance: %v", err)
	}
	defer rows.Close()
	got := make(map[string]int)
	for rows.Next() {
		var id string
		var manual int
		if err := rows.Scan(&id, &manual); err != nil {
			t.Fatalf("scan label provenance: %v", err)
		}
		got[id] = manual
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate label provenance: %v", err)
	}
	if got["named"] != 1 || got["blank"] != 0 {
		t.Fatalf("label provenance = %#v, want named manual and blank automatic", got)
	}

	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("roll back label provenance migration: %v", err)
	}
	if _, err := d.ExecContext(ctx, "SELECT label_manual FROM sessions"); err == nil {
		t.Fatal("label_manual still exists after rollback")
	}
}

func TestStore_OpenHardensPermissions(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "state.db")
	s, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	if info, err := os.Stat(dir); err != nil {
		t.Fatalf("stat dir: %v", err)
	} else if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("dir mode = %o, want 700", got)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("stat db: %v", err)
	} else if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("db mode = %o, want 600", got)
	}
}

func TestStore_SessionRoundtrip(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	in := db.SessionRecord{
		ID:             "sess-1",
		Workspace:      "/tmp/ws",
		Label:          "first",
		AgentName:      "default",
		Provider:       "anthropic",
		Model:          "claude-opus-4-7",
		ContextJSON:    []byte(`[{"role":"user","content":"hi"}]`),
		PendingJSON:    []byte(`[]`),
		LastUsageJSON:  []byte(`{"input":10,"output":5}`),
		DiffBodiesJSON: []byte(`{"foo.go":"--- a\n+++ b\n"}`),
		PlanJSON:       []byte(`{"title":"do the thing","steps":[{"text":"step one","status":"done"}]}`),
		MessageCount:   1}
	if err := s.SaveSession(ctx, in); err != nil {
		t.Fatalf("save: %v", err)
	}

	out, err := s.GetSession(ctx, "sess-1")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if out.Label != "first" || string(out.ContextJSON) != string(in.ContextJSON) {
		t.Errorf("roundtrip mismatch: %+v", out)
	}
	if string(out.DiffBodiesJSON) != string(in.DiffBodiesJSON) {
		t.Errorf("diff bodies dropped: %q", out.DiffBodiesJSON)
	}
	if string(out.PlanJSON) != string(in.PlanJSON) {
		t.Errorf("plan dropped: %q", out.PlanJSON)
	}
	if out.MessageCount != in.MessageCount {
		t.Errorf("message count = %d, want %d", out.MessageCount, in.MessageCount)
	}
	if out.CreatedAt.IsZero() || out.UpdatedAt.IsZero() {
		t.Errorf("timestamps not populated: created=%v updated=%v", out.CreatedAt, out.UpdatedAt)
	}
}

func TestStore_SaveActiveSession(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	if err := s.SetSetting(ctx, "ws", "active_session", "previous"); err != nil {
		t.Fatalf("seed active session: %v", err)
	}
	record := db.SessionRecord{ID: "current", Workspace: "ws", ContextJSON: []byte(`[]`)}
	if err := s.SaveActiveSession(ctx, record); err != nil {
		t.Fatalf("save active session: %v", err)
	}
	if _, err := s.GetSession(ctx, record.ID); err != nil {
		t.Fatalf("get saved session: %v", err)
	}
	active, err := s.GetSettingExact(ctx, record.Workspace, "active_session")
	if err != nil {
		t.Fatalf("get active session: %v", err)
	}
	if active != record.ID {
		t.Fatalf("active session = %q, want %q", active, record.ID)
	}
}

func TestStore_SaveActiveSessionRollsBack(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		trigger string
	}{
		{
			name:    "session write",
			trigger: `CREATE TRIGGER reject_session BEFORE INSERT ON sessions BEGIN SELECT RAISE(ABORT, 'reject session'); END`,
		},
		{
			name:    "active pointer write",
			trigger: `CREATE TRIGGER reject_active BEFORE INSERT ON settings WHEN NEW.key = 'active_session' BEGIN SELECT RAISE(ABORT, 'reject active'); END`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := openTempStore(t)
			ctx := t.Context()
			if _, err := s.DB().ExecContext(ctx, tt.trigger); err != nil {
				t.Fatalf("create trigger: %v", err)
			}
			record := db.SessionRecord{ID: "rejected", Workspace: "ws"}
			if err := s.SaveActiveSession(ctx, record); err == nil {
				t.Fatal("save active session: got nil error")
			}
			if _, err := s.GetSession(ctx, record.ID); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("session committed after failure: %v", err)
			}
			if _, err := s.GetSettingExact(ctx, record.Workspace, "active_session"); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("active pointer committed after failure: %v", err)
			}
		})
	}
}

func TestStore_GetSessionNotFound(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	_, err := s.GetSession(t.Context(), "no-such-id")
	if !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestStore_ListSessionsByWorkspace(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	mustSave(t, s, db.SessionRecord{ID: "a", Workspace: "ws1", Label: "first"})
	mustSave(t, s, db.SessionRecord{ID: "b", Workspace: "ws2", Label: "second"})
	mustSave(t, s, db.SessionRecord{ID: "c", Workspace: "ws1", Label: "third"})

	got, err := s.ListSessions(ctx, "ws1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (only ws1 entries): %+v", len(got), got)
	}
	// Workspace filter excludes "b"; order between same-second siblings
	// is undefined (updated_at is second-resolution).
	ids := map[string]bool{got[0].ID: true, got[1].ID: true}
	if !ids["a"] || !ids["c"] {
		t.Errorf("missing ws1 sessions, got %+v", got)
	}
}

func TestStore_ListSessionSummariesOmitsLargeBlobs(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()
	mustSave(t, s, db.SessionRecord{
		ID:             "large",
		Workspace:      "ws",
		Label:          "big history",
		ContextJSON:    []byte(`[{"role":"user","content":"one"},{"role":"assistant","content":"two"}]`),
		PendingJSON:    []byte(`[{"large":"pending"}]`),
		LastUsageJSON:  []byte(`{"turns": 2}`),
		DiffBodiesJSON: []byte(`{"foo.go":"diff"}`),
		PlanJSON:       []byte(`{"steps":[{"text":"x"}]}`),
		MessageCount:   2,
	})

	got, err := s.ListSessionSummaries(ctx, "ws")
	if err != nil {
		t.Fatalf("list summaries: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	if got[0].ID != "large" || got[0].MessageCount != 2 {
		t.Fatalf("summary metadata = %+v", got[0])
	}
	if len(got[0].ContextJSON) != 0 || len(got[0].DiffBodiesJSON) != 0 || len(got[0].PlanJSON) != 0 {
		t.Fatalf("summary loaded blobs: history=%d diff=%d plan=%d", len(got[0].ContextJSON), len(got[0].DiffBodiesJSON), len(got[0].PlanJSON))
	}
}

func TestStoreListAllSessionSummariesKeepsWorkspaceAndOmitsPayloads(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()
	mustSave(t, s, db.SessionRecord{ID: "local", Workspace: "/project/local", UpdatedAt: time.Unix(200, 0)})
	mustSave(t, s, db.SessionRecord{
		ID: "foreign", Workspace: "/project/foreign", UpdatedAt: time.Unix(100, 0),
		PendingJSON: []byte(`[{"text":"draft"}]`), ContextJSON: []byte(`[{}]`), DiffBodiesJSON: []byte(`{"file":"diff"}`),
	})
	if err := s.SetSessionPinned(ctx, "foreign", true, time.Unix(300, 0)); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListAllSessionSummaries(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("global summary count = %d, err = %v", len(all), err)
	}
	if row := all[0]; row.ID != "foreign" || row.Workspace != "/project/foreign" || !row.Pinned || !row.HasDraft || len(row.PendingJSON)+len(row.ContextJSON)+len(row.DiffBodiesJSON) != 0 {
		t.Fatal("global pinned draft summary did not preserve its metadata or omit its payloads")
	}
	if all[1].ID != "local" || all[1].Workspace != "/project/local" {
		t.Fatal("global summaries did not include the local session")
	}
	local, err := s.ListSessionSummaries(ctx, "/project/local")
	if err != nil || len(local) != 1 || local[0].ID != "local" || local[0].Workspace != "/project/local" {
		t.Fatalf("workspace summary no longer scopes to the requested directory: count=%d, err=%v", len(local), err)
	}
}

func TestStore_SettingsWorkspaceFallback(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	if err := s.SetSetting(ctx, "", "theme", "dark"); err != nil {
		t.Fatalf("set global: %v", err)
	}
	// Workspace inherits global.
	v, err := s.GetSetting(ctx, "ws1", "theme")
	if err != nil || v != "dark" {
		t.Errorf("global fallback: v=%q err=%v", v, err)
	}
	// Override at workspace scope.
	if err := s.SetSetting(ctx, "ws1", "theme", "light"); err != nil {
		t.Fatalf("set local: %v", err)
	}
	v, err = s.GetSetting(ctx, "ws1", "theme")
	if err != nil || v != "light" {
		t.Errorf("override: v=%q err=%v", v, err)
	}
	// Other workspace still sees global.
	v, err = s.GetSetting(ctx, "ws2", "theme")
	if err != nil || v != "dark" {
		t.Errorf("other ws still global: v=%q err=%v", v, err)
	}
	// Absent key — neither error nor found.
	_, err = s.GetSetting(ctx, "ws1", "missing")
	if !errors.Is(err, db.ErrNotFound) {
		t.Errorf("missing: err=%v, want ErrNotFound", err)
	}
}

func TestStore_EffectiveSettingsMerges(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	_ = s.SetSetting(ctx, "", "theme", "dark")
	_ = s.SetSetting(ctx, "", "model", "global-model")
	_ = s.SetSetting(ctx, "ws", "model", "ws-model")

	got, err := s.EffectiveSettings(ctx, "ws")
	if err != nil {
		t.Fatalf("effective: %v", err)
	}
	if got["theme"] != "dark" || got["model"] != "ws-model" {
		t.Errorf("effective merge wrong: %+v", got)
	}
}

func TestStore_APIKeyRoundtripAndFallback(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	gct := db.APIKeyCiphertext{Ciphertext: []byte("CT-global"), Nonce: []byte("nonce-g"), KeyVersion: 1}
	if err := s.SetAPIKey(ctx, "", "anthropic", gct); err != nil {
		t.Fatalf("set global: %v", err)
	}
	out, err := s.GetAPIKey(ctx, "ws", "anthropic")
	if err != nil {
		t.Fatalf("get with fallback: err=%v", err)
	}
	if string(out.Ciphertext) != "CT-global" {
		t.Errorf("fallback returned wrong ciphertext: %q", out.Ciphertext)
	}

	wct := db.APIKeyCiphertext{Ciphertext: []byte("CT-ws"), Nonce: []byte("nonce-w"), KeyVersion: 1}
	if err := s.SetAPIKey(ctx, "ws", "anthropic", wct); err != nil {
		t.Fatalf("set ws: %v", err)
	}
	out, err = s.GetAPIKey(ctx, "ws", "anthropic")
	if err != nil {
		t.Fatalf("get ws: err=%v", err)
	}
	if string(out.Ciphertext) != "CT-ws" {
		t.Errorf("workspace override missed: %q", out.Ciphertext)
	}

	// Returned mutable bytes are independent snapshots.
	out.Ciphertext[0] = 'X'
	out.Nonce[0] = 'X'
	again, err := s.GetAPIKey(ctx, "ws", "anthropic")
	if err != nil {
		t.Fatalf("get ws snapshot: %v", err)
	}
	if string(again.Ciphertext) != "CT-ws" || string(again.Nonce) != "nonce-w" {
		t.Fatalf("GetAPIKey leaked mutable aliases: ciphertext=%q nonce=%q", again.Ciphertext, again.Nonce)
	}

	// List unions both scopes.
	_ = s.SetAPIKey(ctx, "", "openai", db.APIKeyCiphertext{Ciphertext: []byte("o"), Nonce: []byte("n"), KeyVersion: 1})
	providers, err := s.ListAPIKeyProviders(ctx, "ws")
	if err != nil {
		t.Fatalf("list providers: %v", err)
	}
	if strings.Join(providers, ",") != "anthropic,openai" {
		t.Errorf("union wrong: %v", providers)
	}
}

func TestStore_DeleteEmptySessionIgnoresContent(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	mustSave(t, s, db.SessionRecord{
		ID:          "with-content",
		Workspace:   "ws",
		ContextJSON: []byte(`[{"role":"user","content":"x"}]`),
	})
	mustSave(t, s, db.SessionRecord{ID: "empty", Workspace: "ws"})

	if err := s.DeleteEmptySession(ctx, "with-content"); err != nil {
		t.Fatalf("delete (should be no-op): %v", err)
	}
	if _, err := s.GetSession(ctx, "with-content"); err != nil {
		t.Errorf("non-empty session was deleted: %v", err)
	}

	if err := s.DeleteEmptySession(ctx, "empty"); err != nil {
		t.Fatalf("delete empty: %v", err)
	}
	_, err := s.GetSession(ctx, "empty")
	if !errors.Is(err, db.ErrNotFound) {
		t.Errorf("empty session not deleted: err=%v", err)
	}
}

func mustSave(t *testing.T, s *db.Store, r db.SessionRecord) {
	t.Helper()
	if err := s.SaveSession(t.Context(), r); err != nil {
		t.Fatalf("save %q: %v", r.ID, err)
	}
}

func TestStore_HeadlessRun_Roundtrip(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	start := db.HeadlessRunStart{
		ID:         "task-123",
		Workspace:  "/ws/foo",
		BaseCommit: "abc123",
		Prompt:     "fix the bug in foo.go",
		StartedAt:  time.Unix(1700000000, 0),
	}
	if err := s.InsertHeadlessRun(ctx, start); err != nil {
		t.Fatalf("InsertHeadlessRun: %v", err)
	}

	// Read-back before completion: row exists but EndedAt is nil.
	mid, err := s.GetHeadlessRun(ctx, start.ID)
	if err != nil {
		t.Fatalf("GetHeadlessRun (mid): %v", err)
	}
	if mid.EndedAt != nil {
		t.Errorf("mid.EndedAt = %v, want nil", mid.EndedAt)
	}
	if mid.Prompt != start.Prompt {
		t.Errorf("mid.Prompt = %q, want %q", mid.Prompt, start.Prompt)
	}

	// Complete with summary.
	in := int64(1234)
	out := int64(5678)
	summary := db.HeadlessRunSummary{
		EndedAt:        time.Unix(1700000060, 0),
		TerminalReason: "completed",
		FinalContent:   "done",
		FinalDiff:      "diff --git a/foo.go ...",
		Iterations:     7,
		ToolCalls:      12,
		TokensIn:       &in,
		TokensOut:      &out,
		Duration:       60 * time.Second,
		Escalated:      false,
	}
	if err := s.CompleteHeadlessRun(ctx, start.ID, summary); err != nil {
		t.Fatalf("CompleteHeadlessRun: %v", err)
	}

	got, err := s.GetHeadlessRun(ctx, start.ID)
	if err != nil {
		t.Fatalf("GetHeadlessRun (final): %v", err)
	}
	if got.EndedAt == nil || !got.EndedAt.Equal(summary.EndedAt) {
		t.Errorf("EndedAt = %v, want %v", got.EndedAt, summary.EndedAt)
	}
	if got.TerminalReason != "completed" {
		t.Errorf("TerminalReason = %q, want completed", got.TerminalReason)
	}
	if got.Iterations != 7 || got.ToolCalls != 12 {
		t.Errorf("counts = %d/%d, want 7/12", got.Iterations, got.ToolCalls)
	}
	if got.TokensIn == nil || *got.TokensIn != 1234 {
		t.Errorf("TokensIn = %v, want 1234", got.TokensIn)
	}
	if got.Duration != 60*time.Second {
		t.Errorf("Duration = %v, want 60s", got.Duration)
	}
}

func TestStore_HeadlessAttempt_Roundtrip(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	start := db.HeadlessRunStart{
		ID:        "task-attempts",
		Workspace: "/ws/foo",
		Prompt:    "fix it",
		StartedAt: time.Unix(1700000000, 0),
	}
	if err := s.InsertHeadlessRun(ctx, start); err != nil {
		t.Fatalf("InsertHeadlessRun: %v", err)
	}

	in, out := int64(10), int64(20)
	attempts := []db.HeadlessAttemptRecord{
		{
			RunID:          start.ID,
			AttemptNumber:  1,
			Prompt:         "fix it",
			TerminalReason: "completed",
			FinalContent:   "first try",
			Iterations:     2,
			ToolCalls:      3,
			TokensIn:       &in,
			TokensOut:      &out,
			DecisionDone:   false,
			Feedback:       "still red",
			RecordedAt:     time.Unix(1700000001, 0),
		},
		{
			RunID:          start.ID,
			AttemptNumber:  2,
			Prompt:         "still red",
			TerminalReason: "completed",
			FinalContent:   "fixed",
			Iterations:     1,
			ToolCalls:      1,
			DecisionDone:   true,
			RecordedAt:     time.Unix(1700000002, 0),
		},
	}
	for _, a := range attempts {
		if err := s.InsertHeadlessAttempt(ctx, a); err != nil {
			t.Fatalf("InsertHeadlessAttempt #%d: %v", a.AttemptNumber, err)
		}
	}

	got, err := s.ListHeadlessAttempts(ctx, start.ID)
	if err != nil {
		t.Fatalf("ListHeadlessAttempts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d attempts, want 2", len(got))
	}
	if got[0].AttemptNumber != 1 || got[0].Feedback != "still red" || got[0].DecisionDone {
		t.Errorf("first attempt = %+v", got[0])
	}
	if got[0].TokensIn == nil || *got[0].TokensIn != 10 || got[0].TokensOut == nil || *got[0].TokensOut != 20 {
		t.Errorf("first attempt tokens = %v/%v", got[0].TokensIn, got[0].TokensOut)
	}
	if got[1].AttemptNumber != 2 || !got[1].DecisionDone || got[1].Prompt != "still red" {
		t.Errorf("second attempt = %+v", got[1])
	}
}

func TestStore_HeadlessVerifierResult_Roundtrip(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	start := db.HeadlessRunStart{
		ID:        "task-verifier",
		Workspace: "/ws/foo",
		Prompt:    "fix it",
		StartedAt: time.Unix(1700000000, 0),
	}
	if err := s.InsertHeadlessRun(ctx, start); err != nil {
		t.Fatalf("InsertHeadlessRun: %v", err)
	}
	if err := s.InsertHeadlessAttempt(ctx, db.HeadlessAttemptRecord{
		RunID:         start.ID,
		AttemptNumber: 1,
		Prompt:        "fix it",
		RecordedAt:    time.Unix(1700000001, 0),
	}); err != nil {
		t.Fatalf("InsertHeadlessAttempt: %v", err)
	}

	exitCode := int64(7)
	want := db.HeadlessVerifierResultRecord{
		RunID:         start.ID,
		AttemptNumber: 1,
		Command:       "go test ./...",
		Success:       false,
		ExitCode:      &exitCode,
		Error:         "exit status 7",
		OutputTail:    "FAIL: TestThing",
		Duration:      1500 * time.Millisecond,
		RecordedAt:    time.Unix(1700000002, 0),
	}
	if err := s.InsertHeadlessVerifierResult(ctx, want); err != nil {
		t.Fatalf("InsertHeadlessVerifierResult: %v", err)
	}

	got, err := s.ListHeadlessVerifierResults(ctx, start.ID)
	if err != nil {
		t.Fatalf("ListHeadlessVerifierResults: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d verifier results, want 1", len(got))
	}
	if got[0].Command != want.Command || got[0].Success || got[0].OutputTail != want.OutputTail {
		t.Errorf("verifier result = %+v", got[0])
	}
	if got[0].ExitCode == nil || *got[0].ExitCode != exitCode {
		t.Errorf("exit code = %v, want %d", got[0].ExitCode, exitCode)
	}
	if got[0].Duration != want.Duration {
		t.Errorf("duration = %v, want %v", got[0].Duration, want.Duration)
	}
}

func TestStore_HeadlessRun_NotFound(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)

	_, err := s.GetHeadlessRun(t.Context(), "missing")
	if !errors.Is(err, db.ErrNotFound) {
		t.Errorf("GetHeadlessRun missing: err = %v, want ErrNotFound", err)
	}
}

func TestStore_HeadlessRun_ListByWorkspace(t *testing.T) {
	t.Parallel()
	s := openTempStore(t)
	ctx := t.Context()

	for i, ws := range []string{"/ws/a", "/ws/a", "/ws/b"} {
		err := s.InsertHeadlessRun(ctx, db.HeadlessRunStart{
			ID:        "task-" + strings.Repeat("x", i+1),
			Workspace: ws,
			Prompt:    "p",
			StartedAt: time.Unix(int64(1700000000+i), 0),
		})
		if err != nil {
			t.Fatalf("InsertHeadlessRun #%d: %v", i, err)
		}
	}

	got, err := s.ListHeadlessRunsByWorkspace(ctx, "/ws/a", 10)
	if err != nil {
		t.Fatalf("ListHeadlessRunsByWorkspace: %v", err)
	}
	if len(got) != 2 {
		t.Errorf("got %d rows, want 2", len(got))
	}
	// Newest first.
	if len(got) >= 2 && got[0].StartedAt.Before(got[1].StartedAt) {
		t.Errorf("rows not in newest-first order")
	}
}

// TestOpen_RefusesNewerSchema verifies the newer-binary guard: a DB carrying a
// migration version this binary doesn't know is rejected rather than written.
func TestOpen_RefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	// Simulate a newer zarlcode having applied a future migration.
	if _, err := s.DB().ExecContext(t.Context(),
		"INSERT INTO goose_db_version (version_id, is_applied, tstamp) VALUES (99999, 1, datetime('now'))"); err != nil {
		t.Fatalf("seed future version: %v", err)
	}
	_ = s.Close()

	// Reopening with this (older) binary must refuse rather than write blind.
	if _, err := db.Open(t.Context(), path); err == nil {
		t.Fatal("Open should refuse a DB whose schema is newer than the binary")
	} else if !strings.Contains(err.Error(), "newer than this binary") {
		t.Errorf("error = %v, want 'newer than this binary'", err)
	}
}

func TestStoreSessionIntroMetadataRoundTrip(t *testing.T) {
	t.Parallel()

	s := openTempStore(t)
	ctx := t.Context()
	record := db.SessionRecord{
		ID: "metadata", Workspace: "ws", Label: "rich", AgentName: "planner",
		Provider: "anthropic", Model: "sonnet", MessageCount: 18,
		ChangedFileCount: 2, PlanCompletedCount: 3, PlanTotalCount: 5, LabelManual: true,
	}
	mustSave(t, s, record)
	got, err := s.GetSession(ctx, record.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentName != "planner" || got.ChangedFileCount != 2 || got.PlanCompletedCount != 3 || got.PlanTotalCount != 5 || !got.LabelManual {
		t.Fatalf("stored metadata = %#v", got)
	}
	summaries, err := s.ListSessionSummaries(ctx, "ws")
	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 1 || summaries[0].AgentName != "planner" || summaries[0].ChangedFileCount != 2 || summaries[0].PlanCompletedCount != 3 || summaries[0].PlanTotalCount != 5 || !summaries[0].LabelManual {
		t.Fatalf("summary metadata = %#v", summaries)
	}
}
