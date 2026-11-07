package service_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/library"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music"
	"github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/music/service"
)

func TestLyricsDisabledFallbackDiagnosticExplainsPolicy(t *testing.T) {
	// The diagnostic policy must retain a caller's usable-content marker even
	// when the source failure is informational rather than an error entry.
	problem := music.Problem{Category: "disabled", Provenance: "spotify", HTTPStatus: 403, RetryAt: time.Now().Add(time.Minute)}
	entry := service.ProblemDiagnostic(music.LYRICS, problem, music.Local, true, "")
	if entry.Message != "lyrics fallback disabled; primary source unavailable" || entry.Level != "info" || entry.HTTPStatus != 403 || !entry.Cached {
		t.Fatalf("cached disabled policy diagnostic: %+v", entry)
	}
	ctx := t.Context()
	s, store, _ := newMigrationLyricsFixture(t)
	s.EnableLyricsFallback(&migrationFallback{})
	if err := store.PutLyrics(ctx, "a", migratedLyricsA, library.LyricsRecord{Outcome: "http", Status: 403, RetryAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLyricsFallbackConsent(ctx, false); err != nil {
		t.Fatal(err)
	}
	r, err := s.Get(ctx, music.LYRICS, migratedLyricsA, music.Query{Policy: music.LocalOnly})
	if err != nil || r.Value.(music.LyricsDetails).Problem.Category != "disabled" {
		t.Fatalf("disabled policy: %+v %v", r, err)
	}
	logs, err := s.Get(ctx, music.LOGS, "runtime", music.Query{Policy: music.LocalOnly})
	if err != nil {
		t.Fatal(err)
	}
	entries := logs.Value.(music.LogDetails).Entries
	if len(entries) == 0 {
		t.Fatal("missing disabled fallback diagnostic")
	}
	last := entries[len(entries)-1]
	if last.Message != "lyrics fallback disabled; primary source unavailable" || last.Level != "info" || last.HTTPStatus != 403 || last.Component != "spotify" || last.Cached {
		t.Fatalf("disabled policy was misreported as a terminal provider failure: %+v", last)
	}
}
