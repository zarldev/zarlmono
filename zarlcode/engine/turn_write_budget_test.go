package engine_test

import (
	"testing"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zkit/db"
)

func TestTurnWriteBudgets(t *testing.T) {
	t.Parallel()
	var small engine.TurnWrite
	exact := engine.TurnWrite{Exact: true}
	if small.SaveBudget() != 2*time.Second || exact.BeforeBudget(0) <= small.SaveBudget() {
		t.Fatal("small saves and cold replay scans need distinct budgets")
	}
	if exact.BeforeBudget(3*time.Second) <= exact.BeforeBudget(0) || exact.BeforeBudget(1<<63-1) != engine.MaxTurnSaveTime {
		t.Fatal("previous successful checkpoint must inform but never overflow the cap")
	}
	payload := make([]byte, 1<<20)
	for _, tc := range []struct {
		name  string
		write engine.TurnWrite
	}{
		{"draft", engine.TurnWrite{Record: db.SessionRecord{PendingJSON: payload}}},
		{"context", engine.TurnWrite{Record: db.SessionRecord{ContextJSON: payload}}},
		{"history", engine.TurnWrite{History: []db.SessionHistoryBatch{{Messages: [][]byte{payload}}}}},
		{"transcript", engine.TurnWrite{Transcript: db.TranscriptUpdate{Entries: []db.TranscriptEntry{{PayloadJSON: payload}}}}},
		{"many messages", engine.TurnWrite{Record: db.SessionRecord{MessageCount: 1 << 30}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if budget := tc.write.SaveBudget(); budget <= small.SaveBudget() || budget > engine.MaxTurnSaveTime {
				t.Fatalf("unexpected full save budget: %s", budget)
			}
		})
	}
}
